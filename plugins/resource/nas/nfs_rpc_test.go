package nas

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/buildbarn/go-xdr/pkg/protocols/nfsv3"
	"github.com/buildbarn/go-xdr/pkg/protocols/rpcv2"
)

func nfsPipeClient(t *testing.T, ctx context.Context) (*nfsRPC, net.Conn) {
	t.Helper()
	local, peer := net.Pipe()
	t.Cleanup(func() { local.Close(); peer.Close() })
	client := &nfsRPC{ctx: ctx, conn: local, stop: context.AfterFunc(ctx, func() { local.Close() })}
	t.Cleanup(client.close)
	return client, peer
}

func TestNFSInterruptedRPC(t *testing.T) {
	for _, tc := range []string{"cancel", "disconnect"} {
		t.Run(tc, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			client, peer := nfsPipeClient(t, ctx)
			done := make(chan error, 1)
			go func() {
				_, err := client.call(nfsv3.NFS_PROGRAM_PROGRAM_NUMBER, 3, 0, bytes.NewReader(nil))
				done <- err
			}()
			if _, err := readNFSRecord(peer); err != nil {
				t.Fatal(err)
			}
			if tc == "cancel" {
				cancel()
			} else {
				peer.Close()
			}
			select {
			case err := <-done:
				if err == nil || tc == "cancel" && !errors.Is(err, context.Canceled) {
					t.Fatalf("unexpected RPC interruption: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("NFS request did not stop")
			}
		})
	}
}

func TestNFSRecordBoundaries(t *testing.T) {
	var frame bytes.Buffer
	binary.Write(&frame, binary.BigEndian, uint32(2))
	frame.WriteString("ab")
	binary.Write(&frame, binary.BigEndian, uint32(1<<31|1))
	frame.WriteString("c")
	response, err := readNFSRecord(&frame)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(response)
	if string(data) != "abc" {
		t.Fatalf("unexpected RPC record: %q", data)
	}
	binary.Write(&frame, binary.BigEndian, uint32(1<<31|3<<20))
	if _, err := readNFSRecord(&frame); err == nil {
		t.Fatal("accepted oversized RPC record")
	}
	if _, err := readNFSRecord(bytes.NewReader(make([]byte, 1024*4))); err == nil {
		t.Fatal("accepted too many empty RPC fragments")
	}
}

func TestNFSRepeatedDirectoryCursor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, peer := nfsPipeClient(t, ctx)
	go func() {
		for _, cookie := range []uint64{7, 9, 7} {
			req, err := readNFSRecord(peer)
			if err != nil {
				return
			}
			var call rpcv2.RpcMsg
			if _, err := call.ReadFrom(req); err != nil {
				return
			}
			header := rpcv2.RpcMsg{Xid: call.Xid, Body: &rpcv2.RpcMsgBody_REPLY{
				Rbody: &rpcv2.ReplyBody_MSG_ACCEPTED{Areply: rpcv2.AcceptedReply{ReplyData: &rpcv2.AcceptedReplyData_SUCCESS{}}},
			}}
			page := nfsv3.Readdir3res_NFS3_OK{Resok: nfsv3.Readdir3resok{
				DirAttributes: &nfsv3.PostOpAttr_FALSE{},
				Reply:         nfsv3.Dirlist3{Entries: &nfsv3.Entry3{Name: ".", Cookie: cookie}},
			}}
			var body bytes.Buffer
			header.WriteTo(&body)
			page.WriteTo(&body)
			if err := binary.Write(peer, binary.BigEndian, uint32(1<<31|body.Len())); err != nil {
				return
			}
			if _, err := body.WriteTo(peer); err != nil {
				return
			}
		}
	}()
	f := nfsFile{root: &nfsRoot{client: client}, info: nfsInfo{attr: nfsv3.Fattr3{Type: nfsv3.NF3DIR}}}
	if _, err := f.ReadDir(-1); err == nil || !strings.Contains(err.Error(), "cursor did not progress") {
		t.Fatalf("unexpected cursor result: %v", err)
	}
}
