package nas

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"github.com/jfjallid/go-smb/smb"
)

// 根绑定使用卷标识和文件系统对象 ID，SMB 会话的打开句柄编号在重连后会变化。
func smbRootIdentity(f *smb.File, address, share string) (string, error) {
	data, err := smbQueryInfo(f, share, smb.OInfoFile, smb.FileIdInformation)
	if err != nil || len(data) != 24 || allZero(data[8:]) {
		// 部分 NAS 通过 FileAllInformation 返回 64 位索引，卷序列号由独立查询提供。
		all, err := smbQueryInfo(f, share, smb.OInfoFile, smb.FileAllInformation)
		if err != nil || len(all) < 72 || allZero(all[64:72]) {
			return "", errors.New("SMB root file identity unavailable")
		}
		volume, err := smbQueryInfo(f, share, smb.OInfoFilesystem, 1)
		if err != nil || len(volume) < 18 || allZero(volume[:12]) {
			return "", errors.New("SMB volume identity unavailable")
		}
		data = append(append([]byte{}, volume[:12]...), all[64:72]...)
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(address)+"\x00"+strings.ToLower(share)+"\x00"+string(data)))), nil
}

func allZero(b []byte) bool { return len(bytes.Trim(b, "\x00")) == 0 }

func smbQueryInfo(f *smb.File, share string, kind, class byte) ([]byte, error) {
	req, err := f.NewQueryInfoReq(share, f.FileID(), kind, class, 0, 0, 8192, nil)
	if err != nil {
		return nil, err
	}
	raw, err := req.MarshalBinary()
	if err != nil {
		return nil, err
	}
	reply, err := f.SendRawPDU(raw)
	if err != nil {
		return nil, err
	}
	// 先核对 QUERY_INFO 数据范围，再访问 NAS 返回的身份字段。
	var header smb.Header
	if len(reply) < 72 || header.UnmarshalBinary(reply) != nil || header.Status != smb.StatusOk || header.Command != smb.CommandQueryInfo || binary.LittleEndian.Uint16(reply[64:]) != 9 {
		return nil, errors.New("SMB metadata request rejected")
	}
	offset := int(binary.LittleEndian.Uint16(reply[66:]))
	length := uint64(binary.LittleEndian.Uint32(reply[68:]))
	if offset < 72 || offset > len(reply) || length > uint64(len(reply)-offset) {
		return nil, errors.New("invalid SMB metadata response")
	}
	return reply[offset : offset+int(length)], nil
}
