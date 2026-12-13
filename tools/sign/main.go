// sign signs mikan-addon.json with an ed25519 key for verified Mikan addon sources.
//
//	go run ./tools/sign -new
//	go run ./tools/sign -key-env MIKAN_ADDON_KEY mikan-addon.json > mikan-addon.json.sig
//	go run ./tools/sign -key-env MIKAN_ADDON_KEY -public
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"strings"
)

func main() {
	env := flag.String("key-env", "MIKAN_ADDON_KEY", "env var holding base64 ed25519 seed/key")
	public := flag.Bool("public", false, "print public key")
	fresh := flag.Bool("new", false, "generate new keypair")
	flag.Parse()

	if *fresh {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fail(err)
		}
		fmt.Println("secret (MIKAN_ADDON_KEY):", base64.StdEncoding.EncodeToString(priv.Seed()))
		fmt.Println("public key:", base64.StdEncoding.EncodeToString(pub))
		return
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv(*env)))
	if err != nil {
		fail(fmt.Errorf("%s: %w", *env, err))
	}
	var priv ed25519.PrivateKey
	switch len(raw) {
	case ed25519.SeedSize:
		priv = ed25519.NewKeyFromSeed(raw)
	case ed25519.PrivateKeySize:
		derived := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
		if !bytes.Equal(derived, raw) {
			fail(fmt.Errorf("%s: public key half does not match seed", *env))
		}
		priv = derived
	default:
		fail(fmt.Errorf("%s: %d bytes, want 32 or 64", *env, len(raw)))
	}
	if *public {
		fmt.Println(base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)))
		return
	}
	if flag.NArg() != 1 {
		fail(fmt.Errorf("usage: sign -key-env VAR <file>"))
	}
	data, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		fail(err)
	}
	fmt.Println(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data)))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "sign:", err)
	os.Exit(1)
}
