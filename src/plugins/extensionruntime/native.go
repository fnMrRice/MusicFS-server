package extensionruntime

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// NativeExecutable 将已核准的制品快照写进本次 Worker 的私有目录；调用方退出时移除。
func NativeExecutable(privateDir string, artifact []byte) (string, error) {
	if !filepath.IsAbs(privateDir) || len(artifact) == 0 {
		return "", errors.New("invalid native artifact or private directory")
	}
	name := "plugin-worker"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(privateDir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0500)
	if err != nil {
		return "", err
	}
	_, err = f.Write(artifact)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}
