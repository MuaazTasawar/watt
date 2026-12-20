package secretbox

import (
	"bytes"
	"errors"
	"testing"
)

func TestSealOpen(t *testing.T) {
	box, err := New(bytes.Repeat([]byte{7}, KeySize))
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("0123456789abcdef0123456789abcdef")
	sealed, err := box.Seal(secret, "home-a")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("sealed value contains the plaintext")
	}
	if got, err := box.Open(sealed, "home-a"); err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("Open = %q, %v", got, err)
	}
	if again, _ := box.Seal(secret, "home-a"); bytes.Equal(again, sealed) {
		t.Error("sealing twice gave the same bytes: the nonce is not random")
	}

	other, _ := New(bytes.Repeat([]byte{8}, KeySize))
	altered := bytes.Clone(sealed)
	altered[len(altered)-1] ^= 1
	for name, open := range map[string]func() ([]byte, error){
		"copied to another owner": func() ([]byte, error) { return box.Open(sealed, "home-b") },
		"wrong key":               func() ([]byte, error) { return other.Open(sealed, "home-a") },
		"altered":                 func() ([]byte, error) { return box.Open(altered, "home-a") },
		"truncated":               func() ([]byte, error) { return box.Open(sealed[:10], "home-a") },
		"empty":                   func() ([]byte, error) { return box.Open(nil, "home-a") },
	} {
		if _, err := open(); !errors.Is(err, ErrOpen) {
			t.Errorf("%s: err = %v, want ErrOpen", name, err)
		}
	}
	if _, err := New([]byte("short")); err == nil {
		t.Error("a short key was accepted")
	}
}
