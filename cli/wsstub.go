package main

// When keel agent codex cannot start Codex for Happier, it still opens the socket Happier
// waits for and answers there as a stand-in app-server: initialize succeeds, every other
// request fails with Keel's error, so Happier shows the reason instead of restarting Codex.

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

func codexErrorServer(sock string, cause error) error {
	os.MkdirAll(filepath.Dir(sock), 0o700)
	os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return cause
	}
	defer os.Remove(sock)
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() { <-sigs; ln.Close() }()
	text := "Keel could not start Codex in the sandbox: " + cause.Error()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return cause
		}
		go serveWSError(conn, text)
	}
}

func serveWSError(conn net.Conn, text string) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	sum := sha1.Sum([]byte(req.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+
		base64.StdEncoding.EncodeToString(sum[:])+"\r\n\r\n")
	for {
		op, payload, err := readWSFrame(br)
		if err != nil || op == 8 {
			return
		}
		if op == 9 { // ping
			writeWSFrame(conn, 10, payload)
			continue
		}
		if op != 1 {
			continue
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(payload, &m) != nil || len(m.ID) == 0 || m.Method == "" {
			continue
		}
		var reply any
		if m.Method == "initialize" {
			reply = map[string]any{"id": m.ID, "result": map[string]any{"userAgent": "keel", "platformFamily": "unix", "platformOs": "linux"}}
		} else {
			reply = map[string]any{"id": m.ID, "error": map[string]any{"code": -32603, "message": text}}
		}
		b, _ := json.Marshal(reply)
		writeWSFrame(conn, 1, b)
	}
}

func readWSFrame(r *bufio.Reader) (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > 64<<20 {
		return 0, nil, io.ErrUnexpectedEOF
	}
	var mask [4]byte
	if h[1]&0x80 != 0 {
		if _, err := io.ReadFull(r, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(r, p); err != nil {
		return 0, nil, err
	}
	if h[1]&0x80 != 0 {
		for i := range p {
			p[i] ^= mask[i%4]
		}
	}
	return h[0] & 0x0f, p, nil
}

func writeWSFrame(w io.Writer, op byte, p []byte) error {
	h := []byte{0x80 | op}
	switch {
	case len(p) < 126:
		h = append(h, byte(len(p)))
	case len(p) < 1<<16:
		h = append(h, 126, byte(len(p)>>8), byte(len(p)))
	default:
		h = append(h, 127)
		h = binary.BigEndian.AppendUint64(h, uint64(len(p)))
	}
	_, err := w.Write(append(h, p...))
	return err
}
