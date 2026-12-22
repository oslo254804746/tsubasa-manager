package engine

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"strings"
)

// Clean-room implementation matching the documented Yamabiko v310.29 SOCKS key specification:
// "yb_" + 58 lowercase Crockford base32 characters encoding 32 random bytes || uint32_be(CRC32-IEEE).
const (
	socksKeyPrefix = "yb_"
	socksKeyRand   = 32
	socksKeyTotal  = socksKeyRand + 4 // 36 bytes -> 58 base32 chars
	socksKeyChars  = 58
)

var crockfordBase32 = base32.NewEncoding("0123456789abcdefghjkmnpqrstvwxyz").WithPadding(base32.NoPadding)

// GenerateSocksKey generates a cryptographically random 256-bit Yamabiko-compatible device key.
func GenerateSocksKey() (string, error) {
	var raw [socksKeyTotal]byte
	if _, err := rand.Read(raw[:socksKeyRand]); err != nil {
		return "", err
	}
	checksum := crc32.ChecksumIEEE(raw[:socksKeyRand])
	binary.BigEndian.PutUint32(raw[socksKeyRand:], checksum)
	return socksKeyPrefix + crockfordBase32.EncodeToString(raw[:]), nil
}

// ValidateSocksKey verifies the prefix, length, alphabet, and CRC-32 check digits of a key.
func ValidateSocksKey(input string) error {
	s := strings.ToLower(strings.TrimSpace(input))
	body, ok := strings.CutPrefix(s, socksKeyPrefix)
	if !ok {
		return errors.New("密钥必须以 yb_ 开头")
	}
	body = strings.Map(func(r rune) rune {
		switch r {
		case 'o':
			return '0'
		case 'i', 'l':
			return '1'
		case '-', ' ':
			return -1
		default:
			return r
		}
	}, body)
	if len(body) != socksKeyChars {
		return errors.New("密钥长度无效，应为 yb_ 加 58 位字符")
	}
	decoded, err := crockfordBase32.DecodeString(body)
	if err != nil || len(decoded) != socksKeyTotal {
		return errors.New("密钥包含非法字符")
	}
	want := binary.BigEndian.Uint32(decoded[socksKeyRand:])
	got := crc32.ChecksumIEEE(decoded[:socksKeyRand])
	if want != got {
		return errors.New("密钥校验位不匹配，请检查是否输入有误")
	}
	return nil
}

// ValidDeviceName checks whether name is safe for Yamabiko [socks-keys] TOML table keys.
func ValidDeviceName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
		if !ok {
			return false
		}
	}
	return true
}
