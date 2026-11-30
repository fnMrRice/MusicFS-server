package nas

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/buildbarn/go-xdr/pkg/protocols/rpcv2"
)

// 每条连接串行发送请求。取消根上下文会中断正在进行的套接字读写。
type nfsRPC struct {
	ctx  context.Context
	conn net.Conn
	auth rpcv2.OpaqueAuth
	stop func() bool
	mu   sync.Mutex
	xid  uint32
}

func dialNFSRPC(ctx context.Context, host string, port int, auth rpcv2.OpaqueAuth) (*nfsRPC, error) {
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	client := &nfsRPC{ctx: ctx, conn: conn, auth: auth}
	client.stop = context.AfterFunc(ctx, func() { conn.Close() })
	return client, nil
}

func (c *nfsRPC) close() {
	c.stop()
	c.conn.Close()
}

func (c *nfsRPC) call(program, version, procedure uint32, args io.WriterTo) (*bytes.Reader, error) {
	return c.callWithTimeout(program, version, procedure, args, 30*time.Second)
}

func (c *nfsRPC) callWithTimeout(program, version, procedure uint32, args io.WriterTo, timeout time.Duration) (*bytes.Reader, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	c.xid++
	msg := rpcv2.RpcMsg{Xid: c.xid, Body: &rpcv2.RpcMsgBody_CALL{
		Cbody: rpcv2.CallBody{Rpcvers: 2, Prog: program, Vers: version, Proc: procedure, Cred: c.auth},
	}}
	var frame bytes.Buffer
	frame.Write(make([]byte, 4))
	if _, err := msg.WriteTo(&frame); err != nil {
		return nil, err
	}
	if _, err := args.WriteTo(&frame); err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint32(frame.Bytes()[:4], (1<<31)|uint32(frame.Len()-4))
	if err := c.conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	if _, err := frame.WriteTo(c.conn); err != nil {
		return nil, c.disconnect(err)
	}
	response, err := readNFSRecord(c.conn)
	if err != nil {
		return nil, c.disconnect(err)
	}
	var reply rpcv2.RpcMsg
	if _, err := reply.ReadFrom(response); err != nil {
		return nil, c.disconnect(err)
	}
	body, ok := reply.Body.(*rpcv2.RpcMsgBody_REPLY)
	if !ok || reply.Xid != c.xid {
		return nil, c.disconnect(errors.New("invalid NFS RPC reply"))
	}
	result, ok := body.Rbody.(*rpcv2.ReplyBody_MSG_ACCEPTED)
	if !ok {
		if denied, ok := body.Rbody.(*rpcv2.ReplyBody_MSG_DENIED); ok && denied.Rreply.GetStat() == rpcv2.AUTH_ERROR {
			return nil, fs.ErrPermission
		}
		return nil, errors.New("NFS RPC request denied")
	}
	if status := result.Areply.ReplyData.GetStat(); status != rpcv2.SUCCESS {
		return nil, fmt.Errorf("NFS RPC request failed: %v", status)
	}
	return response, nil
}

func (c *nfsRPC) disconnect(err error) error {
	c.conn.Close()
	if canceled := c.ctx.Err(); canceled != nil {
		return canceled
	}
	return err
}

// RPC 的 TCP 记录可拆成多个分片，对整条回复及分片数分别设上限。
func readNFSRecord(r io.Reader) (*bytes.Reader, error) {
	var data bytes.Buffer
	for range 1024 {
		var header [4]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return nil, err
		}
		marker := binary.BigEndian.Uint32(header[:])
		size := int64(marker & 0x7fffffff)
		if int64(data.Len())+size > 2<<20 {
			return nil, errors.New("NFS RPC reply exceeds limit")
		}
		if _, err := io.CopyN(&data, r, size); err != nil {
			return nil, err
		}
		if marker>>31 != 0 {
			return bytes.NewReader(data.Bytes()), nil
		}
	}
	return nil, errors.New("too many NFS RPC fragments")
}

// rpcbind 的 GETPORT 只返回端口，后续连接继续使用已连接的同一个主机地址。
func nfsServicePort(portmap *nfsRPC, program uint32) (int, error) {
	var mapping [16]byte
	binary.BigEndian.PutUint32(mapping[0:], program)
	binary.BigEndian.PutUint32(mapping[4:], 3)
	binary.BigEndian.PutUint32(mapping[8:], 6)
	res, err := portmap.call(100000, 2, 3, bytes.NewReader(mapping[:]))
	if err != nil {
		return 0, err
	}
	var port uint32
	if err := binary.Read(res, binary.BigEndian, &port); err != nil {
		return 0, err
	}
	if port == 0 || port > 65535 {
		return 0, errors.New("NFS service port unavailable")
	}
	return int(port), nil
}
