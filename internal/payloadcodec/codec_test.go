package payloadcodec_test

import (
	"bytes"
	"crypto/mlkem"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/sdk/converter"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/payloadcodec"
)

func TestMLKEM768CodecRoundTripAndTamperDetection(t *testing.T) {
	seed := make([]byte, mlkem.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	codec, err := payloadcodec.NewMLKEM768Codec("mlkem768-test", seed)
	if err != nil {
		t.Fatalf("NewMLKEM768Codec: %v", err)
	}

	orig, err := converter.GetDefaultDataConverter().ToPayload(map[string]string{
		"title":     "Starfall Protocol",
		"territory": "DE",
	})
	if err != nil {
		t.Fatal(err)
	}

	enc1, err := codec.Encode([]*commonpb.Payload{orig})
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	enc2, err := codec.Encode([]*commonpb.Payload{orig})
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(enc1[0].GetMetadata()[converter.MetadataEncoding]) != payloadcodec.MetadataEncodingEncrypted {
		t.Fatalf("unexpected encoding metadata: %q", enc1[0].GetMetadata()[converter.MetadataEncoding])
	}
	if bytes.Equal(enc1[0].GetData(), enc2[0].GetData()) {
		t.Fatal("expected unique ML-KEM encapsulation and GCM nonce per encode")
	}

	dec, err := codec.Decode(enc1)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	var got map[string]string
	if err := converter.GetDefaultDataConverter().FromPayload(dec[0], &got); err != nil {
		t.Fatalf("FromPayload: %v", err)
	}
	if got["title"] != "Starfall Protocol" || got["territory"] != "DE" {
		t.Fatalf("unexpected decrypted payload: %+v", got)
	}

	// Plaintext payloads pass through untouched.
	pass, err := codec.Decode([]*commonpb.Payload{orig})
	if err != nil || !bytes.Equal(pass[0].GetData(), orig.GetData()) {
		t.Fatalf("expected plaintext passthrough, got err=%v", err)
	}

	// Tampering with ciphertext must fail decryption.
	tampered := &commonpb.Payload{
		Metadata: enc1[0].GetMetadata(),
		Data:     append([]byte(nil), enc1[0].GetData()...),
	}
	tampered.Data[len(tampered.Data)-1] ^= 0xff
	if _, err := codec.Decode([]*commonpb.Payload{tampered}); err == nil {
		t.Fatal("expected tampered ciphertext to fail Decode")
	}
}

func TestLoadMLKEM768CodecFromSeedFile(t *testing.T) {
	seed := make([]byte, mlkem.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mlkem.seed")
	if err := os.WriteFile(path, []byte(hex.EncodeToString(seed)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	codec, err := payloadcodec.LoadMLKEM768CodecFromEnv(func(k string) string {
		if k == "PAYLOAD_ENCRYPTION_SEED_FILE" {
			return path
		}
		return ""
	})
	if err != nil || codec == nil {
		t.Fatalf("expected codec loaded from file, got codec=%v err=%v", codec, err)
	}
}
