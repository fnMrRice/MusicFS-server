package httpfile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

type Plugin struct{}

func (Plugin) Descriptor() resource.Descriptor {
	return resource.Descriptor{ID: "musicfs.resource.http", Name: "HTTP文件读取", Protocols: []string{"http", "https"}}
}

var envName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func (Plugin) ValidateLocation(loc resource.Location) error {
	u, err := url.Parse(loc.Root)
	if err != nil || len(loc.Root) > 4096 || (loc.Protocol != "http" && loc.Protocol != "https") || u.Scheme != loc.Protocol || u.Hostname() == "" || u.User != nil || u.Opaque != "" || strings.Contains(loc.Root, "#") || strings.HasSuffix(u.Host, ":") {
		return fs.ErrInvalid
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return fs.ErrInvalid
		}
	}
	if u.Path == "" || strings.HasSuffix(u.Path, "/") || !resource.ValidPath(strings.TrimPrefix(u.Path, "/")) || u.Path == "/." || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
		return fs.ErrInvalid
	}
	if loc.Host != "" || loc.Port != 0 || loc.Domain != "" || loc.UID != 0 || loc.GID != 0 {
		return fs.ErrInvalid
	}
	if loc.Username != "" || loc.PasswordEnv != "" {
		if loc.Protocol != "https" || loc.Username == "" || len(loc.Username) > 255 || strings.Contains(loc.Username, ":") || strings.IndexFunc(loc.Username, unicode.IsControl) >= 0 || !envName.MatchString(loc.PasswordEnv) {
			return fs.ErrInvalid
		}
	}
	return nil
}

// 普通 HTTP 没有目录协议。授权文件在虚拟根中恰好占一项。
type fileRoot struct {
	ctx                      context.Context
	cancel                   context.CancelFunc
	loc                      resource.Location
	name, password, identity string
	info                     fileInfo
}

func (p Plugin) OpenRoot(ctx context.Context, loc resource.Location, subdir string) (resource.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := p.ValidateLocation(loc); err != nil {
		return nil, err
	}
	if subdir != "." {
		return nil, fs.ErrNotExist
	}
	u, _ := url.Parse(loc.Root)
	sum := sha256.Sum256([]byte(loc.Protocol + "\x00" + u.Host + "\x00" + u.EscapedPath() + "\x00" + loc.Username))
	var password string
	if loc.PasswordEnv != "" {
		var ok bool
		if password, ok = os.LookupEnv(loc.PasswordEnv); !ok || password == "" {
			return nil, fs.ErrPermission
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &fileRoot{ctx: ctx, cancel: cancel, loc: loc, name: path.Base(u.Path), password: password, identity: hex.EncodeToString(sum[:])}
	resp, err := r.request(http.MethodHead)
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		resp.Body.Close()
		resp, err = r.request(http.MethodGet)
		if err != nil {
			cancel()
			return nil, err
		}
	}
	defer resp.Body.Close()
	if r.info, err = r.metadata(resp); err != nil {
		cancel()
		return nil, err
	}
	return r, nil
}

func (r *fileRoot) Identity() string { return r.identity }

func (r *fileRoot) Close() error { r.cancel(); return nil }

// 固定文件授权只对原 URL 生效，包括认证在内的请求均不跟随重定向。
func (r *fileRoot) request(method string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(r.ctx, method, r.loc.Root, nil)
	if err != nil {
		return nil, fs.ErrInvalid
	}
	if r.loc.Username != "" {
		req.SetBasicAuth(r.loc.Username, r.password)
	}
	return sendFileRequest(req, configuredTransport)
}

func (r *fileRoot) metadata(resp *http.Response) (fileInfo, error) {
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return fileInfo{}, fs.ErrNotExist
	case http.StatusForbidden, http.StatusUnauthorized:
		return fileInfo{}, fs.ErrPermission
	default:
		return fileInfo{}, fs.ErrInvalid
	}
	encoding := resp.Header.Get("Content-Encoding")
	if (encoding != "" && !strings.EqualFold(encoding, "identity")) || resp.Header.Get("Content-Range") != "" {
		return fileInfo{}, fs.ErrInvalid
	}
	modified, _ := http.ParseTime(resp.Header.Get("Last-Modified"))
	return fileInfo{r.name, resp.ContentLength, 0444, modified}, nil
}

func (r *fileRoot) Stat(name string) (fs.FileInfo, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	switch name {
	case ".":
		return fileInfo{".", 0, fs.ModeDir | 0555, r.info.mod}, nil
	case r.name:
		return r.info, nil
	default:
		return nil, fs.ErrNotExist
	}
}

func (r *fileRoot) Open(name string) (fs.File, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	if !resource.ValidPath(name) {
		return nil, fs.ErrInvalid
	}
	if name == "." {
		return &directory{fileInfo: fileInfo{".", 0, fs.ModeDir | 0555, r.info.mod}, entry: fs.FileInfoToDirEntry(r.info)}, nil
	}
	if name != r.name {
		return nil, fs.ErrNotExist
	}
	resp, err := r.request(http.MethodGet)
	if err != nil {
		return nil, err
	}
	info, err := r.metadata(resp)
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	return &file{resp.Body, info}, nil
}

type fileInfo struct {
	name string
	size int64
	mode fs.FileMode
	mod  time.Time
}

func (f fileInfo) Name() string               { return f.name }
func (f fileInfo) Size() int64                { return f.size }
func (f fileInfo) Mode() fs.FileMode          { return f.mode }
func (f fileInfo) ModTime() time.Time         { return f.mod }
func (f fileInfo) IsDir() bool                { return f.mode.IsDir() }
func (f fileInfo) Sys() any                   { return nil }
func (f fileInfo) Stat() (fs.FileInfo, error) { return f, nil }

type file struct {
	io.ReadCloser
	fileInfo
}
type directory struct {
	fileInfo
	entry fs.DirEntry
}

func (d *directory) Read([]byte) (int, error) { return 0, fs.ErrInvalid }
func (d *directory) Close() error             { return nil }
func (d *directory) ReadDir(n int) ([]fs.DirEntry, error) {
	if d.entry == nil {
		if n > 0 {
			return nil, io.EOF
		}
		return []fs.DirEntry{}, nil
	}
	entries := []fs.DirEntry{d.entry}
	d.entry = nil
	return entries, nil
}
