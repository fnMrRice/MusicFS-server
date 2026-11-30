package ftp

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"net"
	"net/textproto"
	"path"
	"strings"
	"time"

	client "github.com/jlaffaye/ftp"
)

const idleTimeout = 30 * time.Second
const maxListingBytes = 16 << 20

// 客户端一个控制连接只容许一个传输；每个打开的文件或目录独占会话。
type session struct {
	ctx     context.Context
	client  *client.ServerConn
	address string
	listing bool
}

func (r *root) connect() (*session, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	s := &session{ctx: r.ctx}
	// 使用 LIST 保留服务器报告的链接类型。库的 MLSD 解析会把某些扩展链接类型视作普通文件。
	c, err := client.Dial(r.address, client.DialWithDialFunc(s.dial), client.DialWithDisabledMLSD(true))
	if err != nil {
		return nil, s.failed("connection")
	}
	s.client = c
	if err := c.Login(r.user, r.password); err != nil {
		s.close()
		return nil, s.failed("login")
	}
	return s, nil
}

func (s *session) close() { _ = s.client.Quit() }

// FTP 错误消息由对端提供，不向宿主转发其中的账号、位置或其他原文。
func (s *session) failed(operation string) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	return errors.New("FTP " + operation + " failed")
}

func (s *session) dial(network, address string) (net.Conn, error) {
	limit := int64(-1)
	if s.address != "" {
		host, _, err := net.SplitHostPort(s.address)
		if err != nil {
			return nil, err
		}
		_, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		// PASV 响应只能指定数据端口，地址固定为控制连接的对端。
		address = net.JoinHostPort(host, port)
		if s.listing {
			limit = maxListingBytes
		}
	}
	dialer := net.Dialer{Timeout: idleTimeout}
	c, err := dialer.DialContext(s.ctx, network, address)
	if err != nil {
		return nil, err
	}
	if s.address == "" {
		s.address = c.RemoteAddr().String()
	}
	return &socket{Conn: c, remaining: limit, stop: context.AfterFunc(s.ctx, func() { _ = c.Close() })}, nil
}

type socket struct {
	net.Conn
	stop      func() bool
	remaining int64
}

func (c *socket) Close() error { c.stop(); return c.Conn.Close() }

func (c *socket) Read(buf []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(idleTimeout)); err != nil {
		return 0, err
	}
	if c.remaining < 0 {
		return c.Conn.Read(buf)
	}
	if c.remaining == 0 {
		var extra [1]byte
		if n, err := c.Conn.Read(extra[:]); n == 0 {
			return 0, err
		}
		return 0, errors.New("FTP directory exceeds listing limit")
	}
	n, err := c.Conn.Read(buf[:min(int64(len(buf)), c.remaining)])
	c.remaining -= int64(n)
	return n, err
}

func (c *socket) Write(buf []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(idleTimeout)); err != nil {
		return 0, err
	}
	return c.Conn.Write(buf)
}

func (s *session) cd(name, expected string) error {
	if err := s.client.ChangeDir(name); err != nil {
		return s.failed("directory access")
	}
	actual, err := s.client.CurrentDir()
	if err != nil || actual != expected && strings.ReplaceAll(actual, `""`, `"`) != expected {
		return fs.ErrPermission
	}
	return nil
}

// 从部署根开始逐段检查类型，再进入子目录并核对服务端工作目录。
func (s *session) enter(base, relative string) (entryInfo, error) {
	dir := base
	if err := s.cd(base, base); err != nil {
		return entryInfo{}, err
	}
	info := entryInfo{Entry: client.Entry{Name: path.Base(base), Type: client.EntryTypeFolder}}
	if relative == "." {
		return info, nil
	}
	for part := range strings.SplitSeq(relative, "/") {
		if !info.IsDir() {
			return entryInfo{}, fs.ErrInvalid
		}
		var err error
		info, err = s.find(part)
		if err != nil {
			return entryInfo{}, err
		}
		if info.IsDir() {
			dir = path.Join(dir, part)
			if err := s.cd("./"+part, dir); err != nil {
				return entryInfo{}, err
			}
		}
	}
	return info, nil
}

func (s *session) find(name string) (entryInfo, error) {
	entries, err := s.list()
	if err != nil {
		return entryInfo{}, err
	}
	for _, e := range entries {
		if e.Name() == name {
			if e.Mode()&fs.ModeSymlink != 0 {
				return entryInfo{}, fs.ErrPermission
			}
			return e, nil
		}
	}
	return entryInfo{}, fs.ErrNotExist
}

func (s *session) list() ([]entryInfo, error) {
	// LIST -a 包含 .nomedia 等隐藏条目。部分 FTP 服务只接受不带选项的 LIST。
	s.listing = true
	defer func() { s.listing = false }()
	rows, err := s.client.List("-a")
	var reply *textproto.Error
	if (err == nil && len(rows) == 0) || (errors.As(err, &reply) && reply.Code >= 500 && reply.Code < 600) {
		rows, err = s.client.List("")
	}
	if err != nil {
		return nil, s.failed("directory listing")
	}
	return directoryEntries(rows)
}

func directoryEntries(rows []*client.Entry) ([]entryInfo, error) {
	entries := make([]entryInfo, 0, len(rows))
	for _, row := range rows {
		if row.Name == "." || row.Name == ".." {
			continue
		}
		if !validPath(row.Name) || strings.Contains(row.Name, "/") || row.Size > math.MaxInt64 {
			return nil, fs.ErrInvalid
		}
		entries = append(entries, entryInfo{*row})
	}
	return entries, nil
}

func (s *session) read(name string) (io.ReadCloser, error) {
	r, err := s.client.Retr("./" + name)
	if err != nil {
		return nil, s.failed("file access")
	}
	return r, nil
}
