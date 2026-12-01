package extensionruntime

import (
	"bufio"
	"errors"
	"io"
	"net"
	"time"

	"github.com/tetratelabs/wazero/experimental/sys"
)

// poll_oneoff 只观察控制管道。Peek 缓存的字节仍由下一次 fd_read 消费。
type pollableInput struct {
	*bufio.Reader
	conn net.Conn
}

func newPollableInput(conn net.Conn) *pollableInput {
	return &pollableInput{bufio.NewReader(conn), conn}
}

func (in *pollableInput) Poll(flag sys.Pflag, milliseconds int32) (bool, sys.Errno) {
	if flag != sys.POLLIN {
		return false, sys.ENOTSUP
	}
	if in.Buffered() > 0 {
		return true, 0
	}
	if milliseconds >= 0 {
		_ = in.conn.SetReadDeadline(time.Now().Add(time.Duration(milliseconds) * time.Millisecond))
		defer in.conn.SetReadDeadline(time.Time{})
	}
	_, err := in.Peek(1)
	if err == nil || errors.Is(err, io.EOF) {
		return true, 0
	}
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		return false, 0
	}
	return false, sys.EIO
}
