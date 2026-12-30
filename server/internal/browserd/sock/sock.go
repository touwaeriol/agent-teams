// Package sock holds the unix socket plumbing shared by the browser service's three processes.
package sock

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"time"
)

// halfClosed bounds how long a connection may stay open after one side has finished sending.
const halfClosed = 5 * time.Minute

// Listen listens on path with the given mode, replacing a socket left by an earlier process.
func Listen(path string, mode fs.FileMode) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, mode); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Dial connects to the unix socket at path.
func Dial(ctx context.Context, path string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", path)
}

// Client is an HTTP client whose every request goes to the unix socket at path.
func Client(path string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return Dial(ctx, path) },
		IdleConnTimeout: time.Minute,
	}}
}

// maxHeader bounds the head of one request; several browsers share the process that reads it.
const maxHeader = 128 << 10

// Serve runs h on l until ctx ends.
func Serve(ctx context.Context, l net.Listener, h http.Handler) error {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: maxHeader}
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	defer stop()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Forward accepts on l and pipes every connection to one made by dial.
func Forward(l net.Listener, dial func() (net.Conn, error)) error {
	for {
		in, err := l.Accept()
		if err != nil {
			return err
		}
		go func() {
			out, err := dial()
			if err != nil {
				in.Close()
				return
			}
			Pipe(in, out)
		}()
	}
}

// Pipe copies both ways until both sides are done, then closes them.
func Pipe(a, b net.Conn) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		copyHalf(a, b)
	}()
	copyHalf(b, a)
	<-done
	a.Close()
	b.Close()
}

func copyHalf(dst, src net.Conn) {
	_, _ = io.Copy(dst, src)
	_ = dst.SetReadDeadline(time.Now().Add(halfClosed))
	if c, ok := dst.(interface{ CloseWrite() error }); ok {
		_ = c.CloseWrite()
		return
	}
	dst.Close()
}

// Buffered is c with the bytes r has already read from it put back in front.
func Buffered(c net.Conn, r *bufio.Reader) net.Conn { return &buffered{Conn: c, r: r} }

type buffered struct {
	net.Conn
	r *bufio.Reader
}

func (b *buffered) Read(p []byte) (int, error) { return b.r.Read(p) }

func (b *buffered) CloseWrite() error {
	if c, ok := b.Conn.(interface{ CloseWrite() error }); ok {
		return c.CloseWrite()
	}
	return b.Conn.Close()
}
