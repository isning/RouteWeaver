package render

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net"
	"strings"

	"golang.org/x/crypto/cryptobyte"
)

// GenerateListenerECHPair creates the RFC 9849 public config and the key
// record accepted by the stock Xray and sing-box server adapters.
func GenerateListenerECHPair(publicName string) (keyPEM, configPEM string, err error) {
	if !validASCIIDNSName(publicName) ||
		net.ParseIP(publicName) != nil || strings.HasSuffix(publicName, ".") ||
		!strings.Contains(publicName, ".") {
		return "", "", fmt.Errorf("请输入有效的 ECH 公开域名")
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	var id [1]byte
	if _, err = rand.Read(id[:]); err != nil {
		return "", "", err
	}
	var config cryptobyte.Builder
	config.AddUint16(0xfe0d) // ECH version.
	config.AddUint16LengthPrefixed(func(body *cryptobyte.Builder) {
		body.AddUint8(id[0])
		body.AddUint16(0x0020) // DHKEM(X25519, HKDF-SHA256).
		body.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(key.PublicKey().Bytes()) })
		body.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) {
			b.AddUint16(1) // HKDF-SHA256.
			b.AddUint16(1) // AES-128-GCM.
		})
		body.AddUint8(0) // No maximum-name-length hint.
		body.AddUint8LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes([]byte(publicName)) })
		body.AddUint16(0) // No extensions.
	})
	record, err := config.Bytes()
	if err != nil {
		return "", "", err
	}
	var public, private cryptobyte.Builder
	public.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(record) })
	private.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(key.Bytes()) })
	private.AddUint16LengthPrefixed(func(b *cryptobyte.Builder) { b.AddBytes(record) })
	publicBytes, err := public.Bytes()
	if err != nil {
		return "", "", err
	}
	privateBytes, err := private.Bytes()
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "ECH KEYS", Bytes: privateBytes})),
		string(pem.EncodeToMemory(&pem.Block{Type: "ECH CONFIGS", Bytes: publicBytes})), nil
}
