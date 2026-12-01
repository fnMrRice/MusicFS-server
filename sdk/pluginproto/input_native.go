//go:build !wasip1

package pluginproto

import "io"

func (*Peer) frameReader(r io.Reader) io.Reader { return r }
