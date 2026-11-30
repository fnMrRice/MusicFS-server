// Package ftp 将部署授权的 FTP 目录提供给只读资源接口。
package ftp

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

type Plugin struct{}

func (Plugin) Descriptor() resource.Descriptor {
	return resource.Descriptor{ID: "musicfs.resource.ftp", Name: "FTP文件读取", Protocols: []string{"ftp"}}
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateLocation 校验 FTP 端点、绝对目录和账号配置，运行时才解析密码。
func (Plugin) ValidateLocation(loc resource.Location) error {
	if loc.Protocol != "ftp" || loc.Host == "" || len(loc.Host) > 253 || strings.ContainsAny(loc.Host, `/\?#@`) ||
		strings.IndexFunc(loc.Host, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 ||
		strings.Contains(loc.Host, ":") && net.ParseIP(loc.Host) == nil || loc.Port < 0 || loc.Port > 65535 {
		return errors.New("invalid FTP endpoint")
	}
	if !strings.HasPrefix(loc.Root, "/") || path.Clean(loc.Root) != loc.Root || loc.Root != "/" && !validPath(loc.Root[1:]) {
		return errors.New("invalid FTP root")
	}
	if loc.Domain != "" || loc.UID != 0 || loc.GID != 0 || strings.IndexFunc(loc.Username, unicode.IsControl) >= 0 ||
		loc.PasswordEnv != "" && (loc.Username == "" || !envName.MatchString(loc.PasswordEnv)) {
		return errors.New("invalid FTP credentials")
	}
	return nil
}

func validPath(name string) bool {
	return resource.ValidPath(name) && len(name) <= 4096 && strings.Count(name, "/") <= 128
}

type root struct {
	ctx                     context.Context
	cancel                  context.CancelFunc
	address, user, password string
	base, subdir            string
}

func (p Plugin) OpenRoot(ctx context.Context, loc resource.Location, subdir string) (resource.Root, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := p.ValidateLocation(loc); err != nil {
		return nil, err
	}
	if !validPath(subdir) {
		return nil, fs.ErrInvalid
	}
	user, password := loc.Username, ""
	if user == "" {
		user, password = "anonymous", "anonymous@"
	}
	if loc.PasswordEnv != "" {
		var ok bool
		password, ok = os.LookupEnv(loc.PasswordEnv)
		if !ok || password == "" || strings.IndexFunc(password, unicode.IsControl) >= 0 {
			return nil, errors.New("FTP credentials unavailable")
		}
	}
	port := loc.Port
	if port == 0 {
		port = 21
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &root{ctx: ctx, cancel: cancel, address: net.JoinHostPort(loc.Host, strconv.Itoa(port)), user: user, password: password, base: loc.Root, subdir: subdir}
	s, info, err := r.open(".")
	if err != nil {
		cancel()
		return nil, err
	}
	// 同一个读取根的后续会话与被动数据连接固定到实际连接的主机。
	r.address = s.address
	s.close()
	if !info.IsDir() {
		cancel()
		return nil, fs.ErrInvalid
	}
	return r, nil
}

func (r *root) Close() error { r.cancel(); return nil }

// FTP 没有可移植的目录对象编号。身份记录实际端点、登录命名空间和已核对的目录。
func (r *root) Identity() string {
	return r.address + "\x00" + r.user + "\x00" + path.Join(r.base, r.subdir)
}

func (r *root) Open(name string) (fs.File, error) {
	if !validPath(name) {
		return nil, fs.ErrInvalid
	}
	s, info, err := r.open(name)
	if err != nil {
		return nil, err
	}
	return &file{session: s, info: info}, nil
}

func (r *root) open(name string) (*session, entryInfo, error) {
	s, err := r.connect()
	if err != nil {
		return nil, entryInfo{}, err
	}
	info, err := s.enter(r.base, path.Join(r.subdir, name))
	if err != nil {
		s.close()
		return nil, entryInfo{}, err
	}
	return s, info, nil
}
