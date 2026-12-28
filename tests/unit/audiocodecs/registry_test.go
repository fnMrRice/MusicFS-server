package audiocodecs_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/audioformat"
	"github.com/fnMrRice/MusicFS-server/src/plugins/audiocodecs"
	"github.com/fnMrRice/MusicFS-server/src/plugins/audioruntime"
	"github.com/fnMrRice/MusicFS-server/src/plugins/plugincontrol"
)

// 同一进程可重复执行测试，各轮使用独立的文件头、扩展名和插件 ID。
var sequence atomic.Uint32

type decoder struct{ audioformat.Decoder }

func (d *decoder) AudioDecoder() audioformat.Decoder                        { return d.Decoder }
func (*decoder) PluginVersion() string                                      { return "1" }
func (*decoder) SetGate(*plugincontrol.Gate)                                {}
func (*decoder) AcquireLease(context.Context) (*plugincontrol.Lease, error) { return nil, nil }

func TestDetectionAndDecodingPreserveRegistrationOrder(t *testing.T) {
	marker := fmt.Sprintf("order%d", sequence.Add(1))
	input := audioformat.Input{Reader: strings.NewReader(marker), Size: int64(len(marker))}
	declare := func(id, result string, priority int) *decoder {
		return &decoder{audioformat.Decoder{
			Detector: audioformat.Detector{
				PluginID: id + "." + marker, Priority: priority, Extensions: []string{"." + id + marker},
				PackageExtensions: []string{".package" + id + marker},
				Probe: func(header []byte, _ int64) (audioformat.Match, bool) {
					return audioformat.Match{Format: result, MIME: "audio/x-order"}, string(header) == marker
				},
			},
			Decode: func(_ context.Context, _ audioformat.Request, input audioformat.Input) (audioformat.Output, error) {
				return audioformat.Output{Input: input}, nil
			},
		}}
	}
	z, a := declare("z", "registered-z", 10), declare("a", "registered-a", 10)
	before := audiocodecs.DefaultRegistry()
	if err := audiocodecs.Register(z.Decoder, nil); err != nil {
		t.Fatal(err)
	}
	first := audiocodecs.DefaultRegistry()
	original := "file" + z.Extensions[0]
	packageOriginal := "file" + z.PackageExtensions[0]
	z.Extensions[0] = ".mutated" + marker
	z.PackageExtensions[0] = ".package-mutated" + marker
	if err := audiocodecs.Register(a.Decoder, nil); err != nil {
		t.Fatal(err)
	}
	if err := audiocodecs.Register(z.Decoder, nil); err == nil {
		t.Fatal("duplicate registration succeeded")
	}
	current := audiocodecs.DefaultRegistry()
	if before.SupportsExtension(original) || !first.SupportsExtension(original) || first.SupportsExtension("file"+a.Extensions[0]) ||
		!current.SupportsExtension(original) || !current.SupportsExtension("file"+a.Extensions[0]) || current.SupportsExtension("file"+z.Extensions[0]) {
		t.Error("registration did not isolate the extension slice or a previous registry snapshot")
	}
	if before.SupportsPackageExtension(packageOriginal) || !first.SupportsPackageExtension(packageOriginal) ||
		!current.SupportsPackageExtension(packageOriginal) || current.SupportsPackageExtension("file"+z.PackageExtensions[0]) ||
		current.SupportsExtension(packageOriginal) {
		t.Error("registration did not isolate package-only extensions")
	}
	match, ok, err := audiocodecs.Detect(input.Reader, input.Size)
	if err != nil || !ok || match.PluginID != z.PluginID {
		t.Errorf("unexpected detection order: %+v, %v", match, err)
	}

	// 覆盖已声明插件时保留原位置。新实例按入参顺序追加，重复 ID 只替换该位置的内容。
	zLive, aLive := declare("z", "live-z", 10), declare("a", "live-a", 10)
	y, b := declare("y", "live-y", 20), declare("b", "live-b", 20)
	replaced := declare("y", "replaced-y", 20)
	higher := declare("b", "higher-b", 21)
	for _, tc := range []struct {
		name      string
		instances []audioruntime.Decoder
		want      *decoder
		admitted  audioruntime.Decoder
	}{
		{"registration", nil, z, nil},
		{"only-second-overridden", []audioruntime.Decoder{aLive}, z, nil},
		{"reversed-overrides", []audioruntime.Decoder{aLive, zLive}, zLive, zLive},
		{"new-instance-order", []audioruntime.Decoder{nil, y, b}, y, y},
		{"repeat-instance", []audioruntime.Decoder{y, b, replaced}, replaced, replaced},
		{"higher-priority", []audioruntime.Decoder{y, higher}, higher, higher},
		{"unchanged-defaults", nil, z, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var admitted audioruntime.Decoder
			admit := func(ctx context.Context, d audioruntime.Decoder, _ audioformat.Request, _ audioformat.Input) (context.Context, error) {
				admitted = d
				return ctx, nil
			}
			got, err := audiocodecs.DecodeAdmitted(t.Context(), tc.instances, audioformat.Request{OutputFormat: "native"}, input, admit)
			if err != nil {
				t.Fatal(err)
			}
			defer got.Close()
			want, _ := tc.want.Probe([]byte(marker), input.Size)
			if len(got.Layers) != 1 || got.Layers[0] != tc.want.PluginID || got.Format != want.Format {
				t.Fatalf("layers=%v format=%s, want %s %s", got.Layers, got.Format, tc.want.PluginID, want.Format)
			}
			if admitted != tc.admitted {
				t.Fatal("admission did not use the selected decoder instance")
			}
		})
	}
	broken := declare("bad", "invalid", 30)
	broken.Decode = nil
	if _, err := audiocodecs.DecodeAdmitted(t.Context(), []audioruntime.Decoder{broken}, audioformat.Request{}, input, nil); err == nil {
		t.Fatal("instance with missing decode callback was accepted")
	}
}
