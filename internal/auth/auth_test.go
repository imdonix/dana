package auth

import (
	"net/http"
	"strings"
	"testing"
)

func TestVerifyMaster(t *testing.T) {
	secret := "a-very-long-master-key-that-is-at-least-32-characters"
	if !VerifyMaster(secret, secret) {
		t.Fatal("identical keys should verify")
	}
	for _, candidate := range []string{"", "short", secret + "x", strings.ToUpper(secret)} {
		if VerifyMaster(candidate, secret) {
			t.Fatalf("candidate %q should not verify", candidate)
		}
	}
	if VerifyMaster(secret, "") {
		t.Fatal("empty expected key must not verify")
	}
}

func TestBearer(t *testing.T) {
	cases := []struct {
		header string
		want   string
		ok     bool
	}{
		{"Bearer abc", "abc", true},
		{"bearer abc", "abc", true},
		{"  Bearer   abc  ", "abc", true},
		{"Basic abc", "", false},
		{"Bearer", "", false},
		{"Bearer a b", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		req, _ := http.NewRequest(http.MethodGet, "/", nil)
		if tc.header != "" {
			req.Header.Set("Authorization", tc.header)
		}
		got, ok := Bearer(req)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("Bearer(%q) = (%q, %v), want (%q, %v)", tc.header, got, ok, tc.want, tc.ok)
		}
	}
}

func TestTokenGeneration(t *testing.T) {
	hash := Hash("token")
	if len(hash) != 64 {
		t.Fatalf("hash length = %d, want 64", len(hash))
	}
	if Hash("token") != hash || Hash("Token") == hash {
		t.Fatal("hash is not deterministic/distinct")
	}
	for i := 0; i < 20; i++ {
		secret, err := NewSecret("dpk_", 24)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(secret, "dpk_") || len(secret) != len("dpk_")+32 {
			t.Fatalf("secret = %q", secret)
		}
		if strings.ContainsAny(secret, "+/=") {
			t.Fatalf("secret is not unpadded base64url: %q", secret)
		}
		id, err := NewID("app_", 10)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(id, "app_") || len(id) != len("app_")+20 {
			t.Fatalf("id = %q", id)
		}
		if strings.ToLower(id) != id {
			t.Fatalf("id %q is not lowercase hex", id)
		}
	}
	a, _ := NewSecret("x_", 16)
	b, _ := NewSecret("x_", 16)
	if a == b {
		t.Fatal("two generated secrets should differ")
	}
}
