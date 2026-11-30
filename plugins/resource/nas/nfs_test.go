package nas

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"net"
	"testing"
	"time"

	"github.com/buildbarn/go-xdr/pkg/protocols/rpcv2"
	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/memfs"
	nfsserver "github.com/willscott/go-nfs"
	nfshelpers "github.com/willscott/go-nfs/helpers"
)

type nfsFixtureExport struct{ nfsserver.Handler }

func (h nfsFixtureExport) Mount(ctx context.Context, conn net.Conn, req nfsserver.MountRequest) (nfsserver.MountStatus, billy.Filesystem, []nfsserver.AuthFlavor) {
	var auth rpcv2.AuthsysParms
	_, err := auth.ReadFrom(bytes.NewReader(req.Cred.Body))
	if err != nil || req.Cred.Flavor != uint32(rpcv2.AUTH_SYS) || auth.Uid != 123 || auth.Gid != 456 || len(auth.Gids) != 0 || string(req.Dirpath) != "/export" {
		return nfsserver.MountStatusErrAcces, nil, nil
	}
	status, root, _ := h.Handler.Mount(ctx, conn, req)
	return status, root, []nfsserver.AuthFlavor{nfsserver.AuthFlavorUnix}
}

func TestNFSReadsGrantedSubtree(t *testing.T) {
	disk := memfs.New()
	if err := disk.MkdirAll("music", 0755); err != nil {
		t.Fatal(err)
	}
	song, err := disk.Create("music/track.flac")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = song.Write([]byte("audio")); err != nil {
		t.Fatal(err)
	}
	if err = song.Close(); err != nil {
		t.Fatal(err)
	}
	if err = disk.Symlink("/private", "music/alias"); err != nil {
		t.Fatal(err)
	}
	if err = disk.MkdirAll("music/files/covers", 0755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"notes.txt": "liner notes", "empty.bin": ""} {
		f, err := disk.Create("music/files/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(f, body); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	peer, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { peer.Close() })
	handler := nfshelpers.NewCachingHandler(nfsFixtureExport{nfshelpers.NewNullAuthHandler(disk)}, 128)
	go nfsserver.Serve(peer, handler)
	port := nfsTestPortmapper(t, peer.Addr().(*net.TCPAddr).Port)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	root, err := (Plugin{}).OpenRoot(ctx, resource.Location{Protocol: "nfs", Host: "127.0.0.1", Port: port, Root: "/export", UID: 123, GID: 456}, "music")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if root.(resource.IdentifiedRoot).Identity() == "" {
		t.Fatal("missing NFS directory identity")
	}
	entries, err := fs.ReadDir(root, ".")
	if err != nil || len(entries) != 3 || entries[0].Name() != "alias" || entries[0].Type()&fs.ModeSymlink == 0 || entries[1].Name() != "files" || entries[2].Name() != "track.flac" {
		t.Fatalf("unexpected directory entries: %v, %v", entries, err)
	}
	checkNASListing(t, ctx, root)
	body, err := fs.ReadFile(root, "track.flac")
	if err != nil || string(body) != "audio" {
		t.Fatalf("NFS read returned %q, %v", body, err)
	}
	file, err := root.Open("track.flac")
	if err != nil {
		t.Fatal(err)
	}
	var part [3]byte
	n, err := file.(io.ReaderAt).ReadAt(part[:], 2)
	file.Close()
	if n != 3 || err != nil || string(part[:]) != "dio" {
		t.Fatalf("unexpected range read: %v, %v, %q", n, err, part)
	}
	for _, name := range []string{"alias", "alias/subtree", "../private"} {
		if _, err := root.Open(name); err == nil {
			t.Fatalf("opened forbidden NFS path %q", name)
		}
	}
	if _, err = root.Open(".nomedia"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected missing-file error: %v", err)
	}
	cancel()
	if _, err = root.Open("track.flac"); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation error: %v", err)
	}
	root.Close()
	if _, err = root.Open("."); !errors.Is(err, fs.ErrClosed) {
		t.Fatalf("unexpected closed-root error: %v", err)
	}
}

// 测试服务器在同一个非特权端口提供 NFS 和 MOUNT，另用回环端口响应 GETPORT。
func nfsTestPortmapper(t *testing.T, servicePort int) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		for range 2 {
			payload, err := readNFSRecord(conn)
			if err != nil {
				return
			}
			var call rpcv2.RpcMsg
			if _, err := call.ReadFrom(payload); err != nil {
				return
			}
			req := call.Body.(*rpcv2.RpcMsgBody_CALL).Cbody
			var mapping [4]uint32
			if err := binary.Read(payload, binary.BigEndian, &mapping); err != nil || req.Prog != 100000 || req.Vers != 2 || req.Proc != 3 || mapping[1] != 3 || mapping[2] != 6 || (mapping[0] != 100003 && mapping[0] != 100005) {
				t.Errorf("unexpected portmapper request: %v", mapping)
				return
			}
			var reply bytes.Buffer
			header := rpcv2.RpcMsg{Xid: call.Xid, Body: &rpcv2.RpcMsgBody_REPLY{
				Rbody: &rpcv2.ReplyBody_MSG_ACCEPTED{Areply: rpcv2.AcceptedReply{ReplyData: &rpcv2.AcceptedReplyData_SUCCESS{}}},
			}}
			if _, err := header.WriteTo(&reply); err != nil {
				return
			}
			binary.Write(&reply, binary.BigEndian, uint32(servicePort))
			if err := binary.Write(conn, binary.BigEndian, uint32(1<<31|reply.Len())); err != nil {
				return
			}
			if _, err := reply.WriteTo(conn); err != nil {
				return
			}
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}
