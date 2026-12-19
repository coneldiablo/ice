package pqchat

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/binary"
	"errors"
)

const (
	keySize               = 32
	maxMessagesPerSession = 1 << 32
)

type messageChain struct {
	secret [keySize]byte
	count  uint64
}

// Each direction advances its own chain. The first half of the HMAC output
// is the one-message key and the second half is the next chain secret.
func (c *messageChain) advance() (cipher.AEAD, [8]byte, error) {
	var sequence [8]byte
	if c.count == maxMessagesPerSession {
		return nil, sequence, errors.New("message limit reached; reconnect for fresh keys")
	}
	binary.BigEndian.PutUint64(sequence[:], c.count)
	mac := hmac.New(sha512.New, c.secret[:])
	mac.Write([]byte("rechat-penguin-message-chain-v3"))
	mac.Write(sequence[:])
	var material [sha512.Size]byte
	derived := mac.Sum(material[:0])
	defer clear(material[:])

	block, err := aes.NewCipher(derived[:keySize])
	if err != nil {
		return nil, sequence, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, sequence, err
	}
	copy(c.secret[:], derived[keySize:])
	c.count++
	return aead, sequence, nil
}
