package nas

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/jfjallid/go-smb/smb"
	"github.com/jfjallid/go-smb/spnego"
)

const smbTimeout = 30 * time.Second

// 将已经连接到授权端点的套接字交给协议库；取消任务会中断握手或正在等待的请求。
type smbSocket struct{ net.Conn }

func (s smbSocket) Dial(string, string) (net.Conn, error) { return s.Conn, nil }
func (s smbSocket) DialContext(context.Context, string, string) (net.Conn, error) {
	return s.Conn, nil
}

type smbRoot struct {
	ctx      context.Context
	client   *smb.Connection
	socket   net.Conn
	stop     func() bool
	once     sync.Once
	share    string
	subdir   string
	identity string
}

func openSMB(ctx context.Context, loc resource.Location, subdir string) (resource.Root, error) {
	if loc.Root == "." || strings.Contains(loc.Root, "/") || !smbPath(loc.Root) || strings.EqualFold(loc.Root, "IPC$") || !smbPath(subdir) {
		return nil, fs.ErrInvalid
	}
	var password string
	if loc.PasswordEnv != "" {
		var found bool
		password, found = os.LookupEnv(loc.PasswordEnv)
		if !found || password == "" || loc.Username == "" {
			return nil, errors.New("SMB credentials unavailable")
		}
	}
	port := loc.Port
	if port == 0 {
		port = 445
	}
	address := net.JoinHostPort(loc.Host, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: smbTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	r := &smbRoot{ctx: ctx, socket: conn, share: loc.Root, subdir: subdir}
	r.stop = context.AfterFunc(ctx, func() { conn.Close() })
	timeout := r.timeout()
	defer timeout.Stop()
	client, err := smb.NewConnection(smb.Options{
		Host: loc.Host, Port: port, ProxyDialer: smbSocket{conn}, SMB2Only: true,
		DialTimeout: smbTimeout, RequireMessageSigning: loc.Username != "",
		Initiator: &spnego.NTLMInitiator{Domain: loc.Domain, User: loc.Username, Password: password},
	})
	if err != nil {
		r.Close()
		return nil, fmt.Errorf("SMB session setup failed: %w", err)
	}
	r.client = client
	// 授权子树的各级目录句柄持有到会话关闭。拒绝共享写入和删除可避免校验后被重命名或改为链接。
	var granted *smb.File
	for _, name := range smbPrefixes(subdir) {
		granted, err = r.openOne(name, true)
		if err != nil {
			r.Close()
			return nil, err
		}
	}
	r.identity, err = smbRootIdentity(granted, address, r.share)
	if err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func smbPath(name string) bool {
	if !resource.ValidPath(name) || len(name) > 4096 || strings.Count(name, "/") > 128 {
		return false
	}
	if name == "." {
		return true
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.ContainsAny(part, "<>\"|?*") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return false
		}
	}
	return true
}

func smbPrefixes(name string) []string {
	prefixes := []string{"."}
	if name != "." {
		current := "."
		for part := range strings.SplitSeq(name, "/") {
			current = path.Join(current, part)
			prefixes = append(prefixes, current)
		}
	}
	return prefixes
}

func (r *smbRoot) Identity() string { return r.identity }

func (r *smbRoot) timeout() *time.Timer {
	return time.AfterFunc(smbTimeout, func() { r.socket.Close() })
}

func (r *smbRoot) Close() error {
	r.once.Do(func() {
		r.stop()
		r.socket.Close()
		if r.client != nil {
			r.client.Close()
		}
	})
	return nil
}

func (r *smbRoot) openOne(name string, directory bool) (*smb.File, error) {
	opts := smb.NewCreateReqOpts()
	opts.ShareAccess = smb.FileShareRead
	opts.DesiredAccess = smb.FAccMaskFileReadAttributes | smb.FAccMaskFileReadData
	opts.CreateOpts = smb.FileOpenReparsePoint
	if directory {
		opts.CreateOpts |= smb.FileDirectoryFile
	}
	wire := strings.ReplaceAll(name, "/", "\\")
	if name == "." {
		wire = ""
	}
	f, err := r.client.OpenFileExt(r.share, wire, opts)
	if err != nil {
		if errors.Is(err, smb.StatusMap[smb.StatusObjectNameNotFound]) || errors.Is(err, smb.StatusMap[smb.StatusObjectPathNotFound]) {
			return nil, fs.ErrNotExist
		}
		return nil, err
	}
	if f.Attributes&smb.FileAttrReparsePoint != 0 || directory && f.Attributes&smb.FileAttrDirectory == 0 || f.EndOfFile > math.MaxInt64 {
		f.CloseFile()
		return nil, fs.ErrPermission
	}
	return f, nil
}

func (r *smbRoot) Open(name string) (fs.File, error) {
	if !smbPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	timeout := r.timeout()
	defer timeout.Stop()
	// 在打开最终对象前临时锁定子树中的中间目录。仅允许对已经打开的普通句柄读取数据。
	prefixes := smbPrefixes(name)
	for i := 1; i < len(prefixes)-1; i++ {
		dir, err := r.openOne(path.Join(r.subdir, prefixes[i]), true)
		if err != nil {
			return nil, err
		}
		defer dir.CloseFile()
	}
	f, err := r.openOne(path.Join(r.subdir, name), false)
	if err != nil {
		return nil, err
	}
	return &smbFile{root: r, remote: f, info: smbInfo{name: path.Base(name), size: f.EndOfFile, modified: f.LastWriteTime, attrs: f.Attributes}}, nil
}
