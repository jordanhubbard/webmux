//go:build darwin || linux

package workerbinding

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testThread = "01a24ecc-be05-74c1-b931-c1acf3f3de6e"

func TestBindingProofRequiresExactInvocationNonceThreadAndLiveCredential(t *testing.T) {
	instance, nonce := strings.Repeat("a", 32), strings.Repeat("b", 32)
	path, pub, cleanup, err := New(instance)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	proof, err := Sign(path, instance, nonce, testThread, CodexVersion)
	if err != nil || !Verify(pub, instance, nonce, testThread, proof) {
		t.Fatal("valid binding refused", err)
	}
	for _, reason := range []string{"nonce", "invocation", "thread", "signature", "version", "contract", "public-key"} {
		p, key := proof, pub
		switch reason {
		case "nonce":
			p.Nonce = strings.Repeat("c", 32)
		case "invocation":
			p.Invocation = strings.Repeat("c", 32)
		case "thread":
			p.Thread = "01a24ecc-bfed-7e83-9709-64cb8b1e2c87"
		case "signature":
			p.Signature = strings.Repeat("0", 128)
		case "version":
			p.Version = "unqualified"
		case "contract":
			p.Contract = "other"
		case "public-key":
			key = strings.Repeat("0", 64)
		}
		if Verify(key, instance, nonce, testThread, p) {
			t.Fatal("changed proof accepted", reason)
		}
	}
	if _, err = Sign(path, strings.Repeat("c", 32), nonce, testThread, CodexVersion); err == nil {
		t.Fatal("another invocation read credential")
	}
	if _, err = Sign(path, instance, nonce, "not-a-thread", CodexVersion); err == nil {
		t.Fatal("invalid native thread signed")
	}
	cleanup()
	if _, err = Sign(path, instance, nonce, testThread, CodexVersion); err == nil {
		t.Fatal("deleted invocation kept signing")
	}
}
func TestBindingCredentialRefusesPublicFilesSymlinksAndMalformedKeys(t *testing.T) {
	instance, nonce := strings.Repeat("a", 32), strings.Repeat("b", 32)
	path, _, cleanup, err := New(instance)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if err = os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = Sign(path, instance, nonce, testThread, CodexVersion); err == nil {
		t.Fatal("public key file accepted")
	}
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "symlink.json")
	if err = os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err = Sign(link, instance, nonce, testThread, CodexVersion); err == nil {
		t.Fatal("credential symlink accepted")
	}
	var c credential
	data, _ := os.ReadFile(path)
	json.Unmarshal(data, &c)
	c.PrivateKey = strings.Repeat("a", 128)
	data, _ = json.Marshal(c)
	os.WriteFile(path, data, 0600)
	if _, err = Sign(path, instance, nonce, testThread, CodexVersion); err == nil {
		t.Fatal("inconsistent private key accepted")
	}
}
