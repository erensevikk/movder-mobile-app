package config

import (
	"bytes"
	"os"
	"os/exec"
	"testing"
)

func TestJWTSecret(t *testing.T) {
	if os.Getenv("MOVDER_JWT_CHILD") == "1" {
		MustJWTSecret()
		return
	}
	t.Setenv("JWT_SECRET", "test-only-key")
	if MustJWTSecret() != "test-only-key" {
		t.Fatal("Yapılandırılan anahtar okunamadı")
	}
	for _, value := range []string{"", "  ", "default_secret"} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestJWTSecret$")
		cmd.Env = append(os.Environ(), "MOVDER_JWT_CHILD=1", "JWT_SECRET="+value)
		output, err := cmd.CombinedOutput()
		if err == nil || !bytes.Contains(output, []byte("JWT_SECRET")) {
			t.Fatalf("Geçersiz JWT anahtarı reddedilmedi: %v", err)
		}
	}
}
