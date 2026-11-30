// Package smbfixture 在回环地址运行带认证的 SMB2/3 测试共享。
package smbfixture

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"net"
	"path"
	"strings"
	"testing"

	"github.com/fnMrRice/MusicFS-server/sdk/resource"
	"github.com/jfjallid/go-smb/ntlmssp"
	"github.com/jfjallid/go-smb/smb"
	"github.com/jfjallid/go-smb/smb/server"
	"github.com/jfjallid/go-smb/smb/server/filevfs"
)

// 上游测试服务的文件后端未提供卷/文件 ID。夹具为固定目录树补充该查询并模拟一个重解析点。
type share struct{ server.VFS }

func (v share) QueryFileInfo(ctx context.Context, h server.Handle, class byte) (any, uint32, error) {
	if class == smb.FileIdInformation {
		id := sha256.Sum256([]byte("test volume/" + h.Path()))
		return id[:24], smb.StatusOk, nil
	}
	return v.VFS.QueryFileInfo(ctx, h, class)
}

func (v share) Create(ctx context.Context, session *server.Session, req server.CreateRequest) (server.CreateResult, uint32, error) {
	result, status, err := v.VFS.Create(ctx, session, req)
	if path.Base(strings.ReplaceAll(req.Path, "\\", "/")) == "junction" {
		result.Info.Attributes |= smb.FileAttrReparsePoint
	}
	return result, status, err
}

func Start(t *testing.T, directory string) resource.Location {
	t.Helper()
	vfs, err := filevfs.New(filevfs.Options{Root: directory})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	password := rand.Text()
	t.Setenv("MUSICFS_TEST_SMB_SECRET", password)
	srv := &server.Server{Config: &server.ServerConfig{Authenticator: &server.MapAuthenticator{
		Domain: "WORKGROUP", Accounts: map[string]*server.Account{"reader": {NTHash: ntlmssp.Ntowfv1(password)}},
	}}}
	srv.RegisterShare("library", server.Share{Type: smb.ShareTypeDisk, VFS: share{vfs}})
	go srv.Serve(listener)
	t.Cleanup(func() { srv.Close() })
	return resource.Location{ID: "test", Protocol: "smb", Root: "library", Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port, Domain: "WORKGROUP", Username: "reader", PasswordEnv: "MUSICFS_TEST_SMB_SECRET"}
}
