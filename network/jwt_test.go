package network

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var jwtNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

// signJWT makes a compact JWS of claims with header, signed by sign over the
// signing input.
func signJWT(t testing.TB, header, claims map[string]any, sign func(input []byte) []byte) string {
	t.Helper()
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(c)
	return input + "." + base64.RawURLEncoding.EncodeToString(sign([]byte(input)))
}

func hs256(key []byte) func([]byte) []byte {
	return func(input []byte) []byte {
		m := hmac.New(sha256.New, key)
		m.Write(input)
		return m.Sum(nil)
	}
}

func rs256(t testing.TB, key *rsa.PrivateKey) func([]byte) []byte {
	return func(input []byte) []byte {
		sum := sha256.Sum256(input)
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		return sig
	}
}

func es256(t testing.TB, key *ecdsa.PrivateKey) func([]byte) []byte {
	return func(input []byte) []byte {
		sum := sha256.Sum256(input)
		r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		return sig
	}
}

// presentJWT runs a JWTVerifier on token presented as a type 5 identity.
func presentJWT(opts JWTOptions, token string) (*VerifiedIdentity, error) {
	return JWTVerifier(opts)(context.Background(), &AssociationRequest{UserIdentity: JWTIdentity(token)})
}

func TestJWTVerifier(t *testing.T) {
	hmacKey := []byte("a shared secret of enough length for HS256")
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	opts := JWTOptions{
		Key: func(kid, alg string) (any, error) {
			switch {
			case alg == "HS256" && kid == "h":
				return hmacKey, nil
			case alg == "RS256" && kid == "r":
				return &rsaKey.PublicKey, nil
			case alg == "ES256" && kid == "e":
				return &ecKey.PublicKey, nil
			}
			return nil, errors.New("no such key")
		},
		Audience: "IDENT", Issuer: "https://issuer.example",
		Leeway: time.Minute, Now: func() time.Time { return jwtNow },
	}
	good := map[string]any{"sub": "alice", "aud": "IDENT", "iss": "https://issuer.example",
		"exp": jwtNow.Add(time.Hour).Unix(), "nbf": jwtNow.Add(-time.Hour).Unix(), "role": "radiologist"}
	with := func(k string, v any) map[string]any {
		c := map[string]any{}
		for key, value := range good {
			c[key] = value
		}
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
		return c
	}

	for _, c := range []struct {
		name  string
		token string
		ok    bool
	}{
		{"HS256", signJWT(t, map[string]any{"alg": "HS256", "kid": "h", "typ": "JWT"}, good, hs256(hmacKey)), true},
		{"RS256", signJWT(t, map[string]any{"alg": "RS256", "kid": "r"}, good, rs256(t, rsaKey)), true},
		{"ES256", signJWT(t, map[string]any{"alg": "ES256", "kid": "e"}, good, es256(t, ecKey)), true},
		{"audience in a list", signJWT(t, map[string]any{"alg": "HS256", "kid": "h"}, with("aud", []string{"other", "IDENT"}), hs256(hmacKey)), true},
		{"expired within leeway", signJWT(t, map[string]any{"alg": "HS256", "kid": "h"}, with("exp", jwtNow.Add(-30*time.Second).Unix()), hs256(hmacKey)), true},

		{"expired", signJWT(t, map[string]any{"alg": "HS256", "kid": "h"}, with("exp", jwtNow.Add(-2*time.Minute).Unix()), hs256(hmacKey)), false},
		{"no exp", signJWT(t, map[string]any{"alg": "HS256", "kid": "h"}, with("exp", nil), hs256(hmacKey)), false},
		{"not yet valid", signJWT(t, map[string]any{"alg": "HS256", "kid": "h"}, with("nbf", jwtNow.Add(2*time.Minute).Unix()), hs256(hmacKey)), false},
		{"wrong audience", signJWT(t, map[string]any{"alg": "HS256", "kid": "h"}, with("aud", "OTHER"), hs256(hmacKey)), false},
		{"wrong issuer", signJWT(t, map[string]any{"alg": "HS256", "kid": "h"}, with("iss", "https://evil.example"), hs256(hmacKey)), false},
		{"no subject", signJWT(t, map[string]any{"alg": "HS256", "kid": "h"}, with("sub", nil), hs256(hmacKey)), false},
		{"wrong key", signJWT(t, map[string]any{"alg": "HS256", "kid": "h"}, good, hs256([]byte("another secret"))), false},
		{"alg none", signJWT(t, map[string]any{"alg": "none", "kid": "h"}, good, func([]byte) []byte { return nil }), false},
		{"alg switched to HS256 over an RSA key", signJWT(t, map[string]any{"alg": "HS256", "kid": "r"}, good, hs256([]byte("x"))), false},
		{"RS256 header, HMAC key", signJWT(t, map[string]any{"alg": "RS256", "kid": "h"}, good, rs256(t, rsaKey)), false},
		{"JWE", "eyJhbGciOiJSU0EtT0FFUCIsImVuYyI6IkEyNTZHQ00ifQ.a.b.c.d", false},
		{"crit header", signJWT(t, map[string]any{"alg": "HS256", "kid": "h", "crit": []string{"exp"}}, good, hs256(hmacKey)), false},
		{"two parts", "a.b", false},
		{"bad base64", "!!.??.**", false},
		{"empty", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			id, err := presentJWT(opts, c.token)
			if c.ok {
				if err != nil || id == nil || id.Subject != "alice" || id.Type != UserIdentityJWT || id.Claims["role"] != "radiologist" {
					t.Errorf("%+v, %v", id, err)
				}
				return
			}
			if err == nil || !errors.Is(err, ErrIdentityRefused) {
				t.Errorf("accepted, or refused without ErrIdentityRefused: %+v, %v", id, err)
			}
			if err != nil && c.token != "" && len(c.token) > 20 && strings.Contains(err.Error(), c.token) {
				t.Errorf("the error holds the token: %v", err)
			}
		})
	}

	// A password item is not a token.
	if _, err := JWTVerifier(opts)(context.Background(), &AssociationRequest{UserIdentity: PasswordIdentity("a", "b")}); !errors.Is(err, ErrIdentityRefused) {
		t.Errorf("a password item: %v", err)
	}
	// An ES256 signature that is not 64 bytes is refused, not read as DER.
	if _, err := presentJWT(opts, signJWT(t, map[string]any{"alg": "ES256", "kid": "e"}, good,
		func([]byte) []byte { return make([]byte, 70) })); err == nil {
		t.Error("a 70-byte ES256 signature was accepted")
	}
}

// FuzzJWTVerifier: any token, whatever its parts hold, is accepted or
// refused, never a panic, and none is accepted without the key's signature.
func FuzzJWTVerifier(f *testing.F) {
	key := []byte("fuzz key")
	f.Add(signJWT(f, map[string]any{"alg": "HS256"}, map[string]any{"sub": "a", "exp": jwtNow.Add(time.Hour).Unix()}, hs256(key)))
	f.Add("eyJhbGciOiJub25lIn0.eyJzdWIiOiJhIn0.")
	f.Add("a.b.c")
	opts := JWTOptions{Key: func(string, string) (any, error) { return key, nil }, Now: func() time.Time { return jwtNow }}
	f.Fuzz(func(t *testing.T, token string) {
		id, err := presentJWT(opts, token)
		if err == nil {
			parts := strings.Split(token, ".")
			want := base64.RawURLEncoding.EncodeToString(hs256(key)([]byte(parts[0] + "." + parts[1])))
			if len(parts) != 3 || parts[2] != want || id == nil {
				t.Fatalf("accepted %q without its signature", token)
			}
		}
	})
}
