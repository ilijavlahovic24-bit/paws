package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
)

var errInvalidKey = errors.New("nevažeći API ključ")

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// newKey returns the full key (displayed only once), the prefix, and the SHA-256 hash of the secret part.
func newKey(env string) (full, prefix string, hash []byte, err error) {
	prefix, err = randomHex(6)
	if err != nil {
		return "", "", nil, err
	}
	secret, err := randomHex(24)
	if err != nil {
		return "", "", nil, err
	}
	sum := sha256.Sum256([]byte(secret))
	return "paws_" + env + "_" + prefix + "_" + secret, prefix, sum[:], nil
}

// parseKey razbija paws_<env>_<prefix>_<secret>.
func parseKey(key string) (prefix, secret string, err error) {
	parts := strings.Split(key, "_")
	if len(parts) != 4 || parts[0] != "paws" || parts[2] == "" || parts[3] == "" {
		return "", "", errInvalidKey
	}
	return parts[2], parts[3], nil
}

func secretMatches(secret string, stored []byte) bool {
	sum := sha256.Sum256([]byte(secret))
	return subtle.ConstantTimeCompare(sum[:], stored) == 1
}
