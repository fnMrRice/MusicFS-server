package resources_test

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fnMrRice/MusicFS-server/src/core/domain"
	"github.com/fnMrRice/MusicFS-server/tests/testkit"
	"go.yaml.in/yaml/v3"
)

type fixture struct {
	pid                              int
	base, token, cache, media, music string
	done                             <-chan error
	binaries                         map[string]string
}

const localInstance = "b1548e96-3081-5c9c-8376-bf290e369d51"

func binaryHash(t *testing.T, path string) string {
	t.Helper()
	file, err := os.Open(path)
	check(t, err)
	defer file.Close()
	digest := sha256.New()
	_, err = io.Copy(digest, file)
	check(t, err)
	return fmt.Sprintf("%x", digest.Sum(nil))
}

func startServer(t *testing.T, files int, lifetime time.Duration) fixture {
	t.Helper()
	dir := t.TempDir()
	tools := map[string]string{}
	binaries := map[string]string{}
	for _, name := range []string{"ffmpeg", "ffprobe", "fpcalc"} {
		path, err := filepath.Abs(os.Getenv("MUSICFS_" + strings.ToUpper(name)))
		check(t, err)
		tools[name], binaries[name] = path, binaryHash(t, path)
	}
	server := filepath.Join(dir, "musicfs")
	if runtime.GOOS == "windows" {
		server += ".exe"
	}
	build := exec.Command("go", "build", "-mod=readonly", "-buildvcs=false", "-o", server, testkit.ProgramPackage("musicfs"))
	build.Dir = testkit.RepositoryRoot()
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build server: %v %s", err, output)
	}
	binaries["musicfs"] = binaryHash(t, server)
	provider, digest := testkit.InstallLocalFilesArtifact(t)
	binaries["musicfs.plugin.source.localfiles.wasm"] = digest
	music := filepath.Join(dir, "synthetic audio")
	check(t, os.Mkdir(music, 0700))
	// 每个批次独占一组不同的合成 PCM，避免复用已算出的哈希或指纹。
	workers := min(runtime.GOMAXPROCS(0), 8)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < files; i += workers {
				name := filepath.Join(music, fmt.Sprintf("synthetic-%04d.wav", i))
				if err := os.WriteFile(name, wave(180, i), 0600); err != nil {
					errs[worker] = err
					return
				}
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		check(t, err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	check(t, err)
	address := listener.Addr().String()
	check(t, listener.Close())
	f := fixture{base: "http://" + address, token: domain.NewID(), cache: filepath.Join(dir, "cache"), media: filepath.Join(dir, "media"), music: music, binaries: binaries}
	dataRoot := filepath.Join(dir, "data")
	t.Setenv("MUSICFS_DATA_ROOT", dataRoot)
	testkit.SetLocalMusicDirectories(t, dataRoot, map[string]string{"local": music}, nil)
	configuration := map[string]any{
		"configVersion": 1, "listen": address, "allowLoopbackHttp": true, "allowedOrigins": []string{f.base},
		"dataRoot": dataRoot, "mediaRoot": f.media, "cacheRoot": f.cache,
		"maxSessions": 8, "maxProcessing": 2, "maxCacheBytes": 128 << 20,
		"discovery":      map[string]any{"enabled": false},
		"hashing":        map[string]any{"auto": false, "maxConcurrent": 1, "bytesPerSecond": 4 << 20},
		"fingerprinting": map[string]any{"enabled": true, "fpcalcPath": tools["fpcalc"], "fpcalcSha256": binaries["fpcalc"], "maxConcurrent": 1, "timeoutSeconds": 30},
		"plugins": []any{
			map[string]any{"pluginId": "musicfs.plugin.source.localfiles", "executable": provider, "sha256": digest, "enabled": true, "instances": []any{
				map[string]any{"instanceId": localInstance, "enabled": true, "importDefaults": map[string]any{"importLyrics": false, "importArtwork": false}, "config": map[string]any{"musicRoots": []any{map[string]any{"id": "local", "name": "Synthetic audio", "path": "local://local"}}}},
			}},
			map[string]any{"pluginId": "musicfs.plugin.decoder.ffmpeg", "enabled": true, "instances": []any{
				map[string]any{"instanceId": "16b003e5-1bab-52bb-be10-0e83ec1c40ea", "enabled": true, "config": map[string]any{"ffmpegPath": tools["ffmpeg"], "ffprobePath": tools["ffprobe"]}},
			}},
		},
	}
	data, err := yaml.Marshal(configuration)
	check(t, err)
	path := filepath.Join(dir, "server.yaml")
	check(t, os.WriteFile(path, testkit.DeploymentFixture(t, data, path), 0600))
	ctx, cancel := context.WithTimeout(t.Context(), lifetime)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, server, "serve", "--config", path, "--startup-mode", "client-managed")
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "MUSICFS_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "MUSICFS_ACCESS_TOKEN="+f.token)
	log, err := os.Create(filepath.Join(dir, "server.log"))
	check(t, err)
	cmd.Stdout, cmd.Stderr = log, log
	check(t, cmd.Start())
	f.pid = cmd.Process.Pid
	done := make(chan error, 1)
	f.done = done
	go func() { done <- cmd.Wait(); close(done); _ = log.Close() }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("owned server did not stop")
		}
	})
	probe := &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone(), Timeout: 2 * time.Second}
	defer probe.CloseIdleConnections()
	for deadline := time.Now().Add(60 * time.Second); ; {
		response, e := probe.Get(f.base + "/api/v1/health/ready")
		if e == nil {
			_ = response.Body.Close()
			if response.StatusCode == 200 {
				return f
			}
		}
		select {
		case e := <-done:
			b, _ := os.ReadFile(log.Name())
			t.Fatalf("server exited: %v %s", e, b)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("server readiness timed out")
		}
		time.Sleep(30 * time.Millisecond)
	}
}

func wave(seconds, seed int) []byte {
	b := make([]byte, 44+seconds*48000*2)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 48000)
	binary.LittleEndian.PutUint32(b[28:], 96000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(len(b)-44))
	// 两路频率原本每 64 和 7 步循环，每 448 个种子调整副频率以保持样本唯一。
	const samplesPerStep = 48000 / 4
	for quarter := range seconds * 4 {
		step := quarter + seed
		hz := 220 * math.Pow(2, float64((step*7+step/8)%24)/12)
		secondaryHz := 110 + float64(step%7)*31 + float64(seed/448)
		for i := quarter * samplesPerStep; i < (quarter+1)*samplesPerStep; i++ {
			at := float64(i) / 48000
			x := .18*(.7+.3*math.Sin(2*math.Pi*3*at))*math.Sin(2*math.Pi*hz*at) + .09*math.Sin(2*math.Pi*secondaryHz*at)
			binary.LittleEndian.PutUint16(b[44+i*2:], uint16(int16(x*32767)))
		}
	}
	return b
}

func TestResourceSyntheticLongRunSources(t *testing.T) {
	// 第 57 轮开始时，首个种子会走完整个频率循环。
	if sha256.Sum256(wave(1, 0)) == sha256.Sum256(wave(1, 448)) {
		t.Fatal("synthetic audio repeated on a later cycle")
	}
}
