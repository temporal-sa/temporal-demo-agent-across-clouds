package payloadcodec

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/mlkem"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/sdk/converter"
	"google.golang.org/protobuf/proto"
)

const (
	MetadataEncodingEncrypted = "binary/encrypted-mlkem768"
	MetadataEncryptionKeyID   = "encryption-key-id"
	DefaultKeyID              = "mlkem768-v1"
)

// MLKEM768Codec encrypts Temporal payloads with a fresh per-payload AES-256-GCM
// key encapsulated under a NIST FIPS 203 ML-KEM-768 keypair. Wire layout:
// [1088B ML-KEM-768 ciphertext || 12B GCM nonce || AES-256-GCM ciphertext+tag].
type MLKEM768Codec struct {
	keyID string
	dk    *mlkem.DecapsulationKey768
	ek    *mlkem.EncapsulationKey768
}

var _ converter.PayloadCodec = (*MLKEM768Codec)(nil)

func NewMLKEM768Codec(keyID string, seed []byte) (*MLKEM768Codec, error) {
	if len(seed) != mlkem.SeedSize {
		return nil, fmt.Errorf("mlkem768 seed must be %d bytes, got %d", mlkem.SeedSize, len(seed))
	}
	if strings.TrimSpace(keyID) == "" {
		keyID = DefaultKeyID
	}
	dk, err := mlkem.NewDecapsulationKey768(seed)
	if err != nil {
		return nil, fmt.Errorf("create mlkem768 key: %w", err)
	}
	return &MLKEM768Codec{
		keyID: keyID,
		dk:    dk,
		ek:    dk.EncapsulationKey(),
	}, nil
}

// LoadMLKEM768CodecFromEnv builds an MLKEM768Codec from PAYLOAD_ENCRYPTION_SEED
// or PAYLOAD_ENCRYPTION_SEED_FILE (64 bytes in hex or base64). Returns (nil, nil)
// when neither variable is set so encryption stays opt-in.
func LoadMLKEM768CodecFromEnv(getenv func(string) string) (*MLKEM768Codec, error) {
	raw := strings.TrimSpace(getenv("PAYLOAD_ENCRYPTION_SEED"))
	if raw == "" {
		if path := strings.TrimSpace(getenv("PAYLOAD_ENCRYPTION_SEED_FILE")); path != "" {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("read PAYLOAD_ENCRYPTION_SEED_FILE: %w", err)
			}
			raw = strings.TrimSpace(string(data))
		}
	}
	if raw == "" {
		return nil, nil
	}
	seed, err := decodeSeed(raw)
	if err != nil {
		return nil, fmt.Errorf("decode ML-KEM-768 seed: %w", err)
	}
	return NewMLKEM768Codec(getenv("PAYLOAD_ENCRYPTION_KEY_ID"), seed)
}

func (c *MLKEM768Codec) KeyID() string { return c.keyID }

func (c *MLKEM768Codec) Encode(payloads []*commonpb.Payload) ([]*commonpb.Payload, error) {
	out := make([]*commonpb.Payload, len(payloads))
	for i, p := range payloads {
		if p == nil {
			continue
		}
		plain, err := proto.Marshal(p)
		if err != nil {
			return nil, fmt.Errorf("marshal payload: %w", err)
		}
		sealed, err := c.seal(plain)
		if err != nil {
			return nil, err
		}
		out[i] = &commonpb.Payload{
			Metadata: map[string][]byte{
				converter.MetadataEncoding: []byte(MetadataEncodingEncrypted),
				MetadataEncryptionKeyID:    []byte(c.keyID),
			},
			Data: sealed,
		}
	}
	return out, nil
}

func (c *MLKEM768Codec) Decode(payloads []*commonpb.Payload) ([]*commonpb.Payload, error) {
	out := make([]*commonpb.Payload, len(payloads))
	for i, p := range payloads {
		if p == nil || string(p.GetMetadata()[converter.MetadataEncoding]) != MetadataEncodingEncrypted {
			out[i] = p
			continue
		}
		keyID := string(p.GetMetadata()[MetadataEncryptionKeyID])
		if keyID != c.keyID {
			return nil, fmt.Errorf("unknown encryption key ID %q (configured %q)", keyID, c.keyID)
		}
		plain, err := c.open(p.GetData())
		if err != nil {
			return nil, err
		}
		decoded := &commonpb.Payload{}
		if err := proto.Unmarshal(plain, decoded); err != nil {
			return nil, fmt.Errorf("unmarshal decrypted payload: %w", err)
		}
		out[i] = decoded
	}
	return out, nil
}

func (c *MLKEM768Codec) seal(plaintext []byte) ([]byte, error) {
	sharedKey, kemCT := c.ek.Encapsulate()
	block, err := aes.NewCipher(sharedKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	// Bind keyID as AAD so tampering with payload metadata fails authentication.
	buf := make([]byte, 0, len(kemCT)+len(nonce)+len(plaintext)+gcm.Overhead())
	buf = append(buf, kemCT...)
	buf = append(buf, nonce...)
	return gcm.Seal(buf, nonce, plaintext, []byte(c.keyID)), nil
}

func (c *MLKEM768Codec) open(ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < mlkem.CiphertextSize768 {
		return nil, errors.New("encrypted payload shorter than ML-KEM-768 ciphertext")
	}
	kemCT := ciphertext[:mlkem.CiphertextSize768]
	rest := ciphertext[mlkem.CiphertextSize768:]

	sharedKey, err := c.dk.Decapsulate(kemCT)
	if err != nil {
		return nil, fmt.Errorf("mlkem768 decapsulate: %w", err)
	}
	block, err := aes.NewCipher(sharedKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(rest) < gcm.NonceSize()+gcm.Overhead() {
		return nil, errors.New("encrypted payload truncated")
	}
	nonce := rest[:gcm.NonceSize()]
	body := rest[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, body, []byte(c.keyID))
	if err != nil {
		return nil, fmt.Errorf("decrypt payload: %w", err)
	}
	return plain, nil
}

func decodeSeed(raw string) ([]byte, error) {
	if b, err := hex.DecodeString(raw); err == nil && len(b) == mlkem.SeedSize {
		return b, nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(raw); err == nil && len(b) == mlkem.SeedSize {
			return b, nil
		}
	}
	return nil, fmt.Errorf("expected %d-byte hex or base64 seed", mlkem.SeedSize)
}
