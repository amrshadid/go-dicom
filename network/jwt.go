package network

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"time"
)

// JWTOptions are what JWTVerifier checks a JSON Web Token against.
type JWTOptions struct {
	// Key returns the key that verifies a token whose header names key ID
	// kid (empty when it names none) and algorithm alg: a []byte for HS256,
	// an *rsa.PublicKey for RS256, an *ecdsa.PublicKey on P-256 for ES256. A
	// key of another kind for alg refuses the token, so a token cannot have
	// an RSA public key used as an HMAC secret. An error refuses it.
	Key func(kid, alg string) (any, error)
	// Audience, when set, must be the token's "aud" claim or one of them.
	// Issuer, when set, must be its "iss" claim.
	Audience, Issuer string
	// Leeway is how far "exp" and "nbf" may be off, for clocks that differ.
	Leeway time.Duration
	// Now is the time tokens are checked at; nil is time.Now.
	Now func() time.Time
}

// maxJWTLength bounds the token JWTVerifier reads. A User Identity field
// holds at most 65535 bytes in any case (PS3.8 Table 9-14a).
const maxJWTLength = 1 << 16

// JWTVerifier is an SCPConfig.VerifyIdentity that takes a JSON Web Token
// (type 5) in its compact JWS form (RFC 7515, RFC 7519) and accepts it when
// its signature holds under the key opts.Key gives, with HS256, RS256 or
// ES256; when it has an "exp" claim that has not passed and any "nbf" claim
// has; when "aud" and "iss" are the options' Audience and Issuer, where set;
// and when it names a subject ("sub"). The identity's Subject is "sub" and
// its Claims are the token's claims. The algorithm "none", every other
// algorithm, an encrypted token (JWE), and a header with "crit" are
// refused, as is any other type of identity. A refusal wraps
// ErrIdentityRefused and never holds the token. It uses the standard
// library's crypto alone.
func JWTVerifier(opts JWTOptions) func(context.Context, *AssociationRequest) (*VerifiedIdentity, error) {
	return func(_ context.Context, req *AssociationRequest) (*VerifiedIdentity, error) {
		id := req.UserIdentity
		if id == nil {
			return nil, nil
		}
		if id.Type != UserIdentityJWT {
			return nil, errors.Join(ErrIdentityRefused, errors.New("not a JSON Web Token"))
		}
		claims, err := verifyJWT(id.PrimaryField, opts)
		if err != nil {
			return nil, errors.Join(ErrIdentityRefused, err)
		}
		sub, _ := claims["sub"].(string)
		return &VerifiedIdentity{Type: UserIdentityJWT, Subject: sub, Claims: claims}, nil
	}
}

// verifyJWT checks a compact JWS and returns its claims. Its errors say what
// failed, never what the token holds.
func verifyJWT(token []byte, opts JWTOptions) (map[string]any, error) {
	if len(token) > maxJWTLength {
		return nil, errors.New("the token is too long")
	}
	parts := bytes.Split(token, []byte("."))
	if len(parts) == 5 {
		return nil, errors.New("an encrypted token (JWE) is not taken")
	}
	if len(parts) != 3 {
		return nil, errors.New("not a compact JWS of three parts")
	}
	enc := base64.RawURLEncoding.Strict()
	headerJSON, err1 := enc.DecodeString(string(parts[0]))
	claimsJSON, err2 := enc.DecodeString(string(parts[1]))
	signature, err3 := enc.DecodeString(string(parts[2]))
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, errors.New("a part is not base64url")
	}

	var header struct {
		Alg  string          `json:"alg"`
		Kid  string          `json:"kid"`
		Enc  string          `json:"enc"`
		Crit json.RawMessage `json:"crit"`
	}
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return nil, errors.New("the header is not a JSON object")
	}
	if header.Enc != "" {
		return nil, errors.New("an encrypted token (JWE) is not taken")
	}
	if header.Crit != nil {
		// RFC 7515 4.1.11: extensions this verifier does not know must
		// refuse the token, and it knows none.
		return nil, errors.New(`the header has "crit"`)
	}
	switch header.Alg {
	case "HS256", "RS256", "ES256":
	default:
		return nil, fmt.Errorf("algorithm %.20q is not taken; HS256, RS256 and ES256 are", header.Alg)
	}
	if opts.Key == nil {
		return nil, errors.New("JWTOptions.Key is not set")
	}
	key, err := opts.Key(header.Kid, header.Alg)
	if err != nil {
		return nil, fmt.Errorf("no key: %w", err)
	}
	if err := verifyJWS(header.Alg, key, parts[0], parts[1], signature); err != nil {
		return nil, err
	}

	var claims map[string]any
	decoder := json.NewDecoder(bytes.NewReader(claimsJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&claims); err != nil || claims == nil {
		return nil, errors.New("the claims are not a JSON object")
	}
	now := time.Now()
	if opts.Now != nil {
		now = opts.Now()
	}
	exp, ok, err := numericDate(claims, "exp")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New(`the token has no "exp"`)
	}
	if !now.Before(exp.Add(opts.Leeway)) {
		return nil, errors.New("the token has expired")
	}
	nbf, ok, err := numericDate(claims, "nbf")
	if err != nil {
		return nil, err
	}
	if ok && now.Add(opts.Leeway).Before(nbf) {
		return nil, errors.New("the token is not valid yet")
	}
	if opts.Issuer != "" {
		if iss, _ := claims["iss"].(string); iss != opts.Issuer {
			return nil, errors.New("the token's issuer is not the one expected")
		}
	}
	if opts.Audience != "" && !hasAudience(claims["aud"], opts.Audience) {
		return nil, errors.New("the token is not for this audience")
	}
	if sub, _ := claims["sub"].(string); sub == "" {
		return nil, errors.New(`the token names no subject ("sub")`)
	}
	return claims, nil
}

// verifyJWS checks the signature over header.claims with key, which must be
// the kind alg takes.
func verifyJWS(alg string, key any, header, claims, signature []byte) error {
	input := make([]byte, 0, len(header)+1+len(claims))
	input = append(append(append(input, header...), '.'), claims...)
	sum := sha256.Sum256(input)
	bad := errors.New("the signature does not hold")
	switch alg {
	case "HS256":
		secret, ok := key.([]byte)
		if !ok || len(secret) == 0 {
			return fmt.Errorf("the key for HS256 is a %T, not a []byte", key)
		}
		m := hmac.New(sha256.New, secret)
		m.Write(input)
		if !hmac.Equal(m.Sum(nil), signature) {
			return bad
		}
	case "RS256":
		pub, ok := key.(*rsa.PublicKey)
		if !ok || pub == nil {
			return fmt.Errorf("the key for RS256 is a %T, not an *rsa.PublicKey", key)
		}
		if rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], signature) != nil {
			return bad
		}
	case "ES256":
		pub, ok := key.(*ecdsa.PublicKey)
		if !ok || pub == nil || pub.Curve != elliptic.P256() {
			return fmt.Errorf("the key for ES256 is a %T, not an *ecdsa.PublicKey on P-256", key)
		}
		// RFC 7518 3.4: R and S, 32 bytes each, not DER.
		if len(signature) != 64 {
			return bad
		}
		r := new(big.Int).SetBytes(signature[:32])
		s := new(big.Int).SetBytes(signature[32:])
		if !ecdsa.Verify(pub, sum[:], r, s) {
			return bad
		}
	}
	return nil
}

// numericDate reads a NumericDate claim (RFC 7519 2): seconds since the
// epoch, which may have a fraction.
func numericDate(claims map[string]any, name string) (time.Time, bool, error) {
	v, ok := claims[name]
	if !ok {
		return time.Time{}, false, nil
	}
	n, ok := v.(json.Number)
	if !ok {
		return time.Time{}, false, fmt.Errorf("%q is not a number", name)
	}
	f, err := n.Float64()
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 1e15 {
		return time.Time{}, false, fmt.Errorf("%q is not a date", name)
	}
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9)), true, nil
}

// hasAudience reports whether an "aud" claim, a string or a list of them,
// holds want.
func hasAudience(aud any, want string) bool {
	switch a := aud.(type) {
	case string:
		return a == want
	case []any:
		for _, v := range a {
			if s, ok := v.(string); ok && s == want {
				return true
			}
		}
	}
	return false
}
