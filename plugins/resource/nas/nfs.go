package nas

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/buildbarn/go-xdr/pkg/protocols/mount"
	"github.com/buildbarn/go-xdr/pkg/protocols/nfsv3"
	"github.com/buildbarn/go-xdr/pkg/protocols/rpcv2"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
)

type nfsRoot struct {
	client   *nfsRPC
	mount    *nfsRPC
	export   []byte
	dir      nfsv3.NfsFh3
	readSize uint32
	once     sync.Once
	closed   atomic.Bool
}

func openNFS(ctx context.Context, loc resource.Location, subdir string) (resource.Root, error) {
	if loc.Root != "/" && (!strings.HasPrefix(loc.Root, "/") || !resource.ValidPath(loc.Root[1:]) || path.Clean(loc.Root) != loc.Root) || len(loc.Root) > 1024 {
		return nil, fs.ErrInvalid
	}
	port := loc.Port
	if port == 0 {
		port = 111
	}
	mapper, err := dialNFSRPC(ctx, loc.Host, port, rpcv2.OpaqueAuth{})
	if err != nil {
		return nil, err
	}
	defer mapper.close()
	host := mapper.conn.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().String()
	mountPort, err := nfsServicePort(mapper, mount.MOUNT_PROGRAM_PROGRAM_NUMBER)
	if err != nil {
		return nil, err
	}
	dataPort, err := nfsServicePort(mapper, nfsv3.NFS_PROGRAM_PROGRAM_NUMBER)
	if err != nil {
		return nil, err
	}
	var credentials bytes.Buffer
	params := rpcv2.AuthsysParms{Stamp: uint32(time.Now().Unix()), Machinename: "musicfs", Uid: loc.UID, Gid: loc.GID}
	if _, err := params.WriteTo(&credentials); err != nil {
		return nil, err
	}
	auth := rpcv2.OpaqueAuth{Flavor: rpcv2.AUTH_SYS, Body: credentials.Bytes()}
	mounter, err := dialNFSRPC(ctx, host, mountPort, auth)
	if err != nil {
		return nil, err
	}
	var export bytes.Buffer
	if _, err = mount.WriteDirpath(&export, loc.Root); err != nil {
		mounter.close()
		return nil, err
	}
	response, err := mounter.call(mount.MOUNT_PROGRAM_PROGRAM_NUMBER, 3, 1, bytes.NewReader(export.Bytes()))
	if err != nil {
		mounter.close()
		return nil, err
	}
	if response.Len() > 4096 {
		mounter.close()
		return nil, errors.New("NFS mount response exceeds limit")
	}
	mounted, _, err := mount.ReadMountres3(response)
	if err != nil {
		mounter.close()
		return nil, err
	}
	target, ok := mounted.(*mount.Mountres3_MNT3_OK)
	if !ok {
		mounter.close()
		return nil, nfsStatus(nfsv3.Nfsstat3(mounted.GetFhsStatus()))
	}
	root := &nfsRoot{mount: mounter, export: export.Bytes(), dir: nfsv3.NfsFh3{Data: target.Mountinfo.Fhandle}}
	if len(root.dir.Data) == 0 || len(target.Mountinfo.AuthFlavors) > 0 && !slices.Contains(target.Mountinfo.AuthFlavors, int32(rpcv2.AUTH_SYS)) {
		root.Close()
		return nil, fs.ErrPermission
	}
	if root.client, err = dialNFSRPC(ctx, host, dataPort, auth); err == nil {
		err = root.bind(subdir)
	}
	if err != nil {
		root.Close()
		return nil, err
	}
	return root, nil
}

// LOOKUP 只返回当前目录中条目的句柄。逐段确认类型后固定授权子目录，
// 后续的 Open 和 ReadDir 均从该句柄开始，绝不调用 READLINK。
func (r *nfsRoot) bind(subdir string) error {
	fh, info, err := r.resolve(subdir)
	if err != nil {
		return err
	}
	if info.Type != nfsv3.NF3DIR || len(fh.Data) == 0 {
		return fs.ErrPermission
	}
	r.dir = fh
	result, err := nfsCall(r.client, 19, &nfsv3.Fsinfo3args{Fsroot: fh}, nfsv3.ReadFsinfo3res)
	if err != nil {
		return err
	}
	settings := result.(*nfsv3.Fsinfo3res_NFS3_OK).Resok
	r.readSize = min(settings.Rtmax, 256<<10)
	if settings.Rtpref > 0 {
		r.readSize = min(r.readSize, settings.Rtpref)
	}
	if r.readSize == 0 {
		return errors.New("invalid NFS transfer limit")
	}
	return nil
}

func (r *nfsRoot) Identity() string { return hex.EncodeToString(r.dir.Data) }

func (r *nfsRoot) Close() error {
	r.once.Do(func() {
		r.closed.Store(true)
		if r.client != nil {
			r.client.close()
		}
		// NFSv3 的文件句柄无需关闭。显式解除挂载可清理 mountd 的客户端记录。
		r.mount.callWithTimeout(mount.MOUNT_PROGRAM_PROGRAM_NUMBER, 3, 3, bytes.NewReader(r.export), time.Second)
		r.mount.close()
	})
	return nil
}

func (r *nfsRoot) Open(name string) (fs.File, error) {
	if r.closed.Load() {
		return nil, fs.ErrClosed
	}
	if !resource.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	fh, info, err := r.resolve(name)
	if err == nil && (info.Type != nfsv3.NF3REG && info.Type != nfsv3.NF3DIR || info.Size > math.MaxInt64) {
		err = fs.ErrPermission
	}
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return &nfsFile{root: r, fh: fh, info: nfsInfo{name: path.Base(name), attr: info}}, nil
}

func (r *nfsRoot) resolve(name string) (nfsv3.NfsFh3, nfsv3.Fattr3, error) {
	handle := r.dir
	if name == "." {
		attr, err := r.getattr(handle)
		return handle, attr, err
	}
	var attr nfsv3.Fattr3
	for part := range strings.SplitSeq(name, "/") {
		var err error
		handle, attr, err = r.lookup(handle, part)
		if err != nil {
			return handle, attr, err
		}
		if attr.Type == nfsv3.NF3LNK {
			return handle, attr, fs.ErrPermission
		}
	}
	return handle, attr, nil
}

func (r *nfsRoot) lookup(parent nfsv3.NfsFh3, name string) (nfsv3.NfsFh3, nfsv3.Fattr3, error) {
	result, err := nfsCall(r.client, 3, &nfsv3.Lookup3args{What: nfsv3.Diropargs3{Dir: parent, Name: name}}, nfsv3.ReadLookup3res)
	if err != nil {
		return nfsv3.NfsFh3{}, nfsv3.Fattr3{}, err
	}
	found := result.(*nfsv3.Lookup3res_NFS3_OK).Resok
	if len(found.Object.Data) == 0 {
		return nfsv3.NfsFh3{}, nfsv3.Fattr3{}, errors.New("invalid NFS file handle")
	}
	if attr, ok := found.ObjAttributes.(*nfsv3.PostOpAttr_TRUE); ok {
		return found.Object, attr.Attributes, nil
	}
	attr, err := r.getattr(found.Object)
	return found.Object, attr, err
}

func (r *nfsRoot) getattr(fh nfsv3.NfsFh3) (nfsv3.Fattr3, error) {
	result, err := nfsCall(r.client, 1, &nfsv3.Getattr3args{Object: fh}, nfsv3.ReadGetattr3res)
	if err != nil {
		return nfsv3.Fattr3{}, err
	}
	return result.(*nfsv3.Getattr3res_NFS3_OK).Resok.ObjAttributes, nil
}

func nfsCall[T interface{ GetStatus() nfsv3.Nfsstat3 }](client *nfsRPC, procedure uint32, args io.WriterTo, decode func(io.Reader) (T, int64, error)) (T, error) {
	response, err := client.call(nfsv3.NFS_PROGRAM_PROGRAM_NUMBER, 3, procedure, args)
	if err == nil && procedure == 16 && response.Len() > nfsDirectoryPageBytes+128 {
		err = errors.New("NFS directory page exceeds requested limit")
	}
	if err != nil {
		var zero T
		return zero, err
	}
	result, _, err := decode(response)
	if err == nil {
		err = nfsStatus(result.GetStatus())
	}
	return result, err
}

func nfsStatus(status nfsv3.Nfsstat3) error {
	switch status {
	case nfsv3.NFS3_OK:
		return nil
	case nfsv3.NFS3ERR_NOENT:
		return fs.ErrNotExist
	case nfsv3.NFS3ERR_ACCES, nfsv3.NFS3ERR_PERM:
		return fs.ErrPermission
	case nfsv3.NFS3ERR_NOTDIR:
		return syscall.ENOTDIR
	case nfsv3.NFS3ERR_STALE, nfsv3.NFS3ERR_BADHANDLE, nfsv3.NFS3ERR_BAD_COOKIE:
		return errors.New("RESOURCE_CHANGED: stale NFS file handle or directory cursor")
	case nfsv3.NFS3ERR_NOTSUPP:
		return errors.New("UNSUPPORTED: NFS operation unavailable")
	default:
		return fmt.Errorf("NFS operation failed with status %d", status)
	}
}
