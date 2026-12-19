package pqchat

import "testing"

func TestMessageChainUsesSeparateKeys(t *testing.T) {
	chain := messageChain{secret: [keySize]byte{1, 2, 3}}
	peer := chain
	for i := 0; i < 3; i++ {
		sender, sequence, err := chain.advance()
		if err != nil {
			t.Fatal(err)
		}
		receiver, peerSequence, err := peer.advance()
		if err != nil {
			t.Fatal(err)
		}
		if sequence != peerSequence {
			t.Fatal("sender and receiver sequence numbers diverged")
		}
		packet := sender.Seal(nil, nil, []byte("рыба"), sequence[:])
		plaintext, err := receiver.Open(nil, nil, packet, peerSequence[:])
		if err != nil || string(plaintext) != "рыба" {
			t.Fatalf("message %d did not decrypt: %v", i, err)
		}

		nextChain := peer
		followingKey, _, err := nextChain.advance()
		if err != nil {
			t.Fatal(err)
		}
		// Keep the original associated data so only the change of key is tested.
		if _, err := followingKey.Open(nil, nil, packet, sequence[:]); err == nil {
			t.Fatalf("next key decrypted message %d", i)
		}
	}
}
