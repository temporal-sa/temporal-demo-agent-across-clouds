package web_test

import (
	"bytes"
	"crypto"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/sdk/converter"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/payloadcodec"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/temporalcfg"
	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/web"
)

func TestCodecServerJWTEnforcementAndDecode(t *testing.T) {
	// Generate ephemeral RSA keypair and JWKS endpoint acting as Temporal Cloud IdP.
	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const kid = "temporal-test-key"
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var eBuf [4]byte
		binary.BigEndian.PutUint32(eBuf[:], uint32(privKey.E))
		eTrimmed := bytes.TrimLeft(eBuf[:], "\x00")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA",
				"kid": kid,
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(privKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(eTrimmed),
			}},
		})
	}))
	defer jwksSrv.Close()

	seed := make([]byte, mlkem.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	codec, err := payloadcodec.NewMLKEM768Codec("mlkem768-v1", seed)
	if err != nil {
		t.Fatal(err)
	}
	dc := converter.NewCodecDataConverter(converter.GetDefaultDataConverter(), codec)

	srv := web.NewServer(web.ServerDeps{
		Temporal: &fakeTemporal{},
		Config:   temporalcfg.Config{Namespace: "prod-ns", TaskQueue: "agent-across-clouds", GCPTaskQueue: "agent-across-clouds-gcp", UIURL: "https://cloud.temporal.io"},
		Security: temporalcfg.DataSecurity{Codec: codec, DataConverter: dc},
		CodecServer: web.CodecServerConfig{
			Namespace:   "prod-ns",
			CORSOrigin:  "https://cloud.temporal.io",
			JWTIssuer:   "https://login.tmprl.cloud",
			JWKSURL:     jwksSrv.URL,
			JWTAudience: "https://saas-api.tmprl.cloud",
		},
		StaticDir:     t.TempDir(),
		SessionSecret: "test-secret",
	})

	// Encrypt a payload with ML-KEM-768 to send to /codec/decode.
	plain, err := converter.GetDefaultDataConverter().ToPayload("secret-release-brief")
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := codec.Encode([]*commonpb.Payload{plain})
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, err := protojson.Marshal(&commonpb.Payloads{Payloads: encrypted})
	if err != nil {
		t.Fatal(err)
	}

	// 1. CORS preflight succeeds.
	preflight := httptest.NewRequest(http.MethodOptions, "/codec/decode", nil)
	recPre := httptest.NewRecorder()
	srv.ServeHTTP(recPre, preflight)
	if recPre.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on OPTIONS /codec/decode, got %d", recPre.Code)
	}
	if got := recPre.Header().Get("Access-Control-Allow-Origin"); got != "https://cloud.temporal.io" {
		t.Fatalf("unexpected CORS origin: %q", got)
	}

	// 2. Missing JWT -> 401.
	reqNoAuth := httptest.NewRequest(http.MethodPost, "/codec/decode", bytes.NewReader(bodyBytes))
	reqNoAuth.Header.Set("X-Namespace", "prod-ns")
	recNoAuth := httptest.NewRecorder()
	srv.ServeHTTP(recNoAuth, reqNoAuth)
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without JWT, got %d", recNoAuth.Code)
	}

	// 3. Expired JWT -> 401.
	expiredJWT := signRS256JWT(t, privKey, kid, map[string]any{
		"iss": "https://login.tmprl.cloud",
		"aud": "https://saas-api.tmprl.cloud",
		"exp": time.Now().Add(-5 * time.Minute).Unix(),
	})
	reqExp := httptest.NewRequest(http.MethodPost, "/codec/decode", bytes.NewReader(bodyBytes))
	reqExp.Header.Set("Authorization", "Bearer "+expiredJWT)
	reqExp.Header.Set("X-Namespace", "prod-ns")
	recExp := httptest.NewRecorder()
	srv.ServeHTTP(recExp, reqExp)
	if recExp.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on expired JWT, got %d", recExp.Code)
	}

	// 4. Valid JWT but wrong X-Namespace -> 403.
	validJWT := signRS256JWT(t, privKey, kid, map[string]any{
		"iss":         "https://login.tmprl.cloud",
		"aud":         "https://saas-api.tmprl.cloud",
		"exp":         time.Now().Add(10 * time.Minute).Unix(),
		"permissions": []string{"prod-ns:read"},
	})
	reqWrongNS := httptest.NewRequest(http.MethodPost, "/codec/decode", bytes.NewReader(bodyBytes))
	reqWrongNS.Header.Set("Authorization", "Bearer "+validJWT)
	reqWrongNS.Header.Set("X-Namespace", "other-ns")
	recWrongNS := httptest.NewRecorder()
	srv.ServeHTTP(recWrongNS, reqWrongNS)
	if recWrongNS.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on wrong namespace, got %d", recWrongNS.Code)
	}

	// 5. Read-only JWT calling /codec/encode -> 403.
	reqEncode := httptest.NewRequest(http.MethodPost, "/codec/encode", bytes.NewReader(bodyBytes))
	reqEncode.Header.Set("Authorization", "Bearer "+validJWT)
	reqEncode.Header.Set("X-Namespace", "prod-ns")
	recEncode := httptest.NewRecorder()
	srv.ServeHTTP(recEncode, reqEncode)
	if recEncode.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on read-only JWT encoding, got %d", recEncode.Code)
	}

	// 6. Valid JWT + matching namespace -> 200 and returns decrypted plaintext.
	reqOK := httptest.NewRequest(http.MethodPost, "/codec/decode", bytes.NewReader(bodyBytes))
	reqOK.Header.Set("Authorization", "Bearer "+validJWT)
	reqOK.Header.Set("X-Namespace", "prod-ns")
	recOK := httptest.NewRecorder()
	srv.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 on valid JWT decode, got %d: %s", recOK.Code, recOK.Body.String())
	}
	var out commonpb.Payloads
	if err := protojson.Unmarshal(recOK.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal decoded payloads: %v", err)
	}
	var decoded string
	if err := converter.GetDefaultDataConverter().FromPayload(out.Payloads[0], &decoded); err != nil {
		t.Fatalf("FromPayload: %v", err)
	}
	if decoded != "secret-release-brief" {
		t.Fatalf("expected secret-release-brief, got %q", decoded)
	}
}

func signRS256JWT(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()
	hdrJSON, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid})
	claimsJSON, _ := json.Marshal(claims)
	signingInput := base64.RawURLEncoding.EncodeToString(hdrJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}
