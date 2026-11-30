// Package webdav 将获准的 WebDAV 集合公开为只读文件系统。
package webdav

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	dav "github.com/emersion/go-webdav"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

type Plugin struct{}

func (Plugin) Descriptor() resource.Descriptor {
	return resource.Descriptor{ID: "musicfs.resource.webdav", Name: "WebDAV文件读取", Protocols: []string{"webdav"}}
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateLocation 校验部署指定的集合地址和凭据引用，无需建立连接。
func (Plugin) ValidateLocation(loc resource.Location) error {
	if loc.Protocol != "webdav" || loc.Host != "" || loc.Port != 0 || loc.Domain != "" || loc.UID != 0 || loc.GID != 0 ||
		(loc.Username == "") != (loc.PasswordEnv == "") || loc.PasswordEnv != "" && !envName.MatchString(loc.PasswordEnv) ||
		strings.Contains(loc.Username, ":") || strings.IndexFunc(loc.Username, unicode.IsControl) >= 0 {
		return errors.New("invalid WebDAV location or credential reference")
	}
	u, err := url.Parse(loc.Root)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(loc.Root, "?#") || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
		return errors.New("invalid WebDAV collection URL")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return errors.New("invalid WebDAV port")
		}
	}
	if u.Path != "" && u.Path != "/" {
		dir := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/")
		if dir == "." || !resource.ValidPath(dir) {
			return errors.New("invalid WebDAV collection path")
		}
	}
	return nil
}

type root struct {
	ctx      context.Context
	cancel   context.CancelFunc
	client   *dav.Client
	base     string
	identity string
}

func (p Plugin) OpenRoot(ctx context.Context, loc resource.Location, subdir string) (resource.Root, error) {
	if err := p.ValidateLocation(loc); err != nil {
		return nil, err
	}
	if !resource.ValidPath(subdir) {
		return nil, fs.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	u, _ := url.Parse(loc.Root)
	u.Path = path.Join("/", u.Path, subdir)
	u.RawPath = ""
	var client dav.HTTPClient = scopedClient{base: u}
	if loc.PasswordEnv != "" {
		password, ok := os.LookupEnv(loc.PasswordEnv)
		if !ok {
			return nil, errors.New("WebDAV password environment variable is unset")
		}
		client = dav.HTTPClientWithBasicAuth(client, loc.Username, password)
	}
	dc, err := dav.NewClient(client, u.String())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	// WebDAV 的标准文件属性没有通用的集合 inode。以受权端点、路径及账号固定远端命名空间。
	r := &root{ctx: ctx, cancel: cancel, client: dc, base: u.Path,
		identity: fmt.Sprintf("%x", sha256.Sum256([]byte(u.String()+"\x00"+loc.Username)))}
	fi, err := r.stat(ctx, u.Path)
	if err != nil || !fi.IsDir() {
		cancel()
		if err == nil {
			err = fs.ErrInvalid
		}
		return nil, err
	}
	return r, nil
}

func (r *root) Identity() string { return r.identity }

func (r *root) Close() error {
	r.cancel()
	return nil
}

func (r *root) Open(name string) (fs.File, error) {
	if !resource.ValidPath(name) {
		return nil, fs.ErrInvalid
	}
	full := path.Join(r.base, name)
	fi, err := r.stat(r.ctx, full)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	return &file{ctx: ctx, cancel: cancel, root: r, path: full, dir: fi.IsDir()}, nil
}

func (r *root) stat(ctx context.Context, name string) (fileInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	fi, err := r.client.Stat(ctx, name)
	if err != nil {
		return fileInfo{}, err
	}
	if fi == nil || canonicalHref(fi.Path) != name || fi.Size < 0 {
		return fileInfo{}, fs.ErrInvalid
	}
	return fileInfo{fi}, nil
}

func canonicalHref(name string) string {
	if name == "/" {
		return name
	}
	return strings.TrimSuffix(name, "/")
}
