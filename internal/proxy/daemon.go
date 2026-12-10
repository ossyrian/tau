package proxy

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
)

// maxBootstrap bounds the document the server reads.
const maxBootstrap = 4 << 20

// ReadBootstrap reads the Config the host sends the server on stdin. It is the
// only way secrets reach the container: they are never written to its disk.
func ReadBootstrap(r io.Reader) (Config, error) {
	var c Config
	if err := json.NewDecoder(io.LimitReader(r, maxBootstrap+1)).Decode(&c); err != nil {
		return Config{}, fmt.Errorf("bootstrap: %w", err)
	}
	if c.Proxies == nil {
		c.Proxies = map[string]Spec{}
	}
	return c, nil
}

// Listen opens the server's Unix socket. The socket is mode 0660 and owned by
// gid, so only members of that group can connect; the kernel checks that. A
// file left at path by an earlier run is removed first.
func Listen(path string, gid int) (net.Listener, error) {
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chown(path, -1, gid); err != nil {
		ln.Close()
		return nil, err
	}
	if err := os.Chmod(path, 0o660); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}
