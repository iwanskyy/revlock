// Command netgate runs inside a check container and carries connections to the proxy on the host. See internal/netgate.
package main

import (
	"io"
	"net"
	"os"

	"revlock/internal/netgate"
)

// to carries connections the other way: from the host to a server in this container.
func to(port string) {
	m := netgate.New(os.Stdin, os.Stdout)
	for {
		s, err := m.Accept()
		if err != nil {
			return
		}
		go func() {
			c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", port))
			if err != nil {
				if c, err = net.Dial("tcp", net.JoinHostPort("::1", port)); err != nil {
					s.Close()
					return
				}
			}
			netgate.Pipe(c, s)
		}()
	}
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "to" {
		to(os.Args[2])
		return
	}
	l, err := net.Listen("tcp", "127.0.0.1:3128")
	if err != nil {
		os.Stderr.WriteString(err.Error() + "\n")
		os.Exit(1)
	}
	m := netgate.New(os.Stdin, os.Stdout)
	io.WriteString(os.Stderr, "ready\n")
	go func() { <-m.Done(); os.Exit(0) }()
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			s, err := m.Open()
			if err != nil {
				c.Close()
				return
			}
			netgate.Pipe(c, s)
		}()
	}
}
