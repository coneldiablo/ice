package pqchat

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	keyExchange      = tls.SecP384r1MLKEM1024
	handshakeTimeout = 18 * time.Second
	maxMessageBytes  = 32 << 10
)

type Conn struct {
	stream  net.Conn
	tls     *tls.Conn
	census  Census
	in      messageChain
	out     messageChain
	writeMu sync.Mutex
}

func Dial(stream net.Conn, fingerprint string) (*Conn, error) {
	pin, err := hex.DecodeString(strings.TrimSpace(fingerprint))
	if err != nil || len(pin) != sha256.Size {
		return nil, errors.New("server fingerprint must contain 64 hexadecimal digits")
	}

	config := tlsConfig()
	// The server certificate is authenticated by its out-of-band fingerprint.
	config.InsecureSkipVerify = true
	config.VerifyConnection = func(state tls.ConnectionState) error {
		if len(state.PeerCertificates) == 0 {
			return errors.New("server certificate missing")
		}
		cert := state.PeerCertificates[0]
		if fingerprintOf(cert.Raw) != hex.EncodeToString(pin) {
			return errors.New("server certificate fingerprint mismatch")
		}
		now := time.Now()
		if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
			return errors.New("server certificate is outside its validity period")
		}
		return nil
	}

	return handshake(stream, config, false, Census{})
}
func ServerConfig(certificate tls.Certificate) *tls.Config {
	config := tlsConfig()
	config.Certificates = []tls.Certificate{certificate}
	return config
}

func Accept(stream net.Conn, config *tls.Config, census Census) (*Conn, error) {
	return handshake(stream, config, true, census)
}
func tlsConfig() *tls.Config {
	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		MaxVersion:             tls.VersionTLS13,
		CurvePreferences:       []tls.CurveID{keyExchange},
		SessionTicketsDisabled: true,
	}
}

func handshake(stream net.Conn, config *tls.Config, server bool, census Census) (_ *Conn, err error) {
	defer func() {
		if err != nil {
			stream.Close()
		}
	}()
	if err := stream.SetDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return nil, err
	}
	var tunnel *tls.Conn
	if server {
		tunnel = tls.Server(stream, config)
	} else {
		tunnel = tls.Client(stream, config)
	}
	if err := tunnel.Handshake(); err != nil {
		return nil, fmt.Errorf("post-quantum TLS handshake: %w", err)
	}
	if tunnel.ConnectionState().CurveID != keyExchange {
		return nil, errors.New("peer did not negotiate SecP384r1MLKEM1024")
	}
	census, err = exchangeCensus(tunnel, server, census)
	if err != nil {
		return nil, fmt.Errorf("penguin census handshake: %w", err)
	}
	keys, err := penguinKeys(tunnel.ConnectionState(), census)
	if err != nil {
		return nil, err
	}
	defer clear(keys)
	in := messageChain{secret: [keySize]byte(keys[keySize:])}
	out := messageChain{secret: [keySize]byte(keys[:keySize])}
	if server {
		in, out = out, in
	}
	if err := stream.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	return &Conn{stream: stream, tls: tunnel, census: census, in: in, out: out}, nil
}

func (c *Conn) Census() Census {
	return c.census
}

// ReadMessage is called by a single reader. TLS also protects the length prefix.
func (c *Conn) ReadMessage() (_ string, err error) {
	defer func() {
		if err != nil {
			c.stream.Close()
		}
	}()
	var header [4]byte
	if _, err := io.ReadFull(c.tls, header[:]); err != nil {
		return "", err
	}
	aead, sequence, err := c.in.advance()
	if err != nil {
		return "", err
	}
	size := int(binary.BigEndian.Uint32(header[:]))
	if size < aead.Overhead() || size > maxMessageBytes+aead.Overhead() {
		return "", errors.New("invalid encrypted chat message length")
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(c.tls, data); err != nil {
		return "", err
	}
	plain, err := aead.Open(data[:0], nil, data, sequence[:])
	if err != nil {
		return "", fmt.Errorf("authenticate chat message: %w", err)
	}
	return string(plain), nil
}

func (c *Conn) WriteMessage(message string) error {
	if len(message) > maxMessageBytes {
		return errors.New("chat message exceeds the size limit")
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	aead, sequence, err := c.out.advance()
	if err != nil {
		c.stream.Close()
		return err
	}
	size := len(message) + aead.Overhead()
	frame := make([]byte, 4, 4+size)
	binary.BigEndian.PutUint32(frame, uint32(size))
	frame = aead.Seal(frame, nil, []byte(message), sequence[:])
	_, err = c.tls.Write(frame)
	if err != nil {
		c.stream.Close()
	}
	return err
}

func (c *Conn) SetReadDeadline(deadline time.Time) error {
	return c.tls.SetReadDeadline(deadline)
}

func (c *Conn) Close() error { return c.stream.Close() }
