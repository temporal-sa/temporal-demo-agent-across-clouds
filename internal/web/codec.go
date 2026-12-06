package web

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.temporal.io/sdk/converter"

	"github.com/temporal-sa/temporal-demo-agent-across-clouds/internal/temporalcfg"
)

const (
	DefaultTemporalJWTIssuer   = "https://login.tmprl.cloud"
	DefaultTemporalJWKSURL     = "https://login.tmprl.cloud/.well-known/jwks.json"
	DefaultTemporalJWTAudience = "https://saas-api.tmprl.cloud"
)

type CodecServerConfig struct {
	Namespace          string
	CORSOrigin         string
	JWTIssuer          string
	JWKSURL            string
	JWTAudience        string
	AllowInsecureLocal bool
}

func LoadCodecServerConfig(getenv func(string) string, cfg temporalcfg.Config) CodecServerConfig {
	origin := strings.TrimRight(strings.TrimSpace(getenv("CODEC_SERVER_CORS_ORIGIN")), "/")
	if origin == "" {
		origin = cfg.UIURL
	}
	issuer := strings.TrimRight(strings.TrimSpace(getenv("CODEC_SERVER_JWT_ISSUER")), "/")
	if issuer == "" {
		issuer = DefaultTemporalJWTIssuer
	}
	jwksURL := strings.TrimSpace(getenv("CODEC_SERVER_JWT_JWKS_URL"))
	if jwksURL == "" && issuer == DefaultTemporalJWTIssuer {
		jwksURL = DefaultTemporalJWKSURL
	}
	audience := strings.TrimSpace(getenv("CODEC_SERVER_JWT_AUDIENCE"))
	if audience == "" && issuer == DefaultTemporalJWTIssuer {
		audience = DefaultTemporalJWTAudience
	}
	return CodecServerConfig{
		Namespace:          cfg.Namespace,
		CORSOrigin:         origin,
		JWTIssuer:          issuer,
		JWKSURL:            jwksURL,
		JWTAudience:        audience,
		AllowInsecureLocal: strings.EqualFold(strings.TrimSpace(getenv("CODEC_SERVER_ALLOW_INSECURE_LOCAL")), "true"),
	}
}

// newCodecHandler wraps Temporal's official PayloadHTTPHandler (/decode,
// /encode, /download) with CORS and Temporal JWT authorization.
func newCodecHandler(sec temporalcfg.DataSecurity, cfg CodecServerConfig, logger *slog.Logger) (http.Handler, error) {
	var codecs []converter.PayloadCodec
	if sec.Codec != nil {
		codecs = append(codecs, sec.Codec)
	}
	payloadHandler, err := converter.NewPayloadHTTPHandler(converter.PayloadHTTPHandlerOptions{
		PreStorageCodecs: codecs,
		ExternalStorage:  sec.ExternalStorage,
	})
	if err != nil {
		return nil, err
	}

	var auth *jwtAuthorizer
	if cfg.AllowInsecureLocal {
		if logger != nil {
			logger.Warn("codec server JWT verification disabled for local dev server (CODEC_SERVER_ALLOW_INSECURE_LOCAL=true)")
		}
	} else {
		auth = newJWTAuthorizer(cfg)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cfg.CORSOrigin != "" {
			w.Header().Set("Access-Control-Allow-Origin", cfg.CORSOrigin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Namespace")
			w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
			w.Header().Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// Require X-Namespace to match this deployment's Temporal Namespace when
		// provided (or always when JWT auth is enforced).
		ns := strings.TrimSpace(r.Header.Get("X-Namespace"))
		if ns != "" && cfg.Namespace != "" && ns != cfg.Namespace {
			writeProblem(w, http.StatusForbidden, "namespace_mismatch", "Namespace forbidden", "X-Namespace does not match this Codec Server's Temporal Namespace.")
			return
		}

		if auth != nil {
			status, reason := auth.authorize(r.Context(), r, cfg.Namespace)
			if status != http.StatusOK {
				writeProblem(w, status, "codec_unauthorized", http.StatusText(status), reason)
				return
			}
		}

		r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
		payloadHandler.ServeHTTP(w, r)
	}), nil
}

type jwtAuthorizer struct {
	issuer     string
	jwksURL    string
	audience   string
	httpClient *http.Client

	mu        sync.RWMutex
	keys      map[string]crypto.PublicKey
	fetchedAt time.Time
}

func newJWTAuthorizer(cfg CodecServerConfig) *jwtAuthorizer {
	return &jwtAuthorizer{
		issuer:     cfg.JWTIssuer,
		jwksURL:    cfg.JWKSURL,
		audience:   cfg.JWTAudience,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

func (a *jwtAuthorizer) authorize(ctx context.Context, r *http.Request, expectedNS string) (int, string) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || strings.TrimSpace(token) == "" {
		return http.StatusUnauthorized, "Missing Bearer JWT in Authorization header."
	}

	claims, err := a.verifyToken(ctx, strings.TrimSpace(token))
	if err != nil {
		return http.StatusUnauthorized, err.Error()
	}

	reqNS := strings.TrimSpace(r.Header.Get("X-Namespace"))
	if reqNS == "" {
		return http.StatusForbidden, "Missing X-Namespace header."
	}
	if expectedNS != "" && reqNS != expectedNS {
		return http.StatusForbidden, "Requested namespace is not served by this Codec Server."
	}

	if len(claims.Permissions) > 0 {
		needWrite := strings.HasSuffix(r.URL.Path, "/encode")
		if !hasNamespacePermission(claims.Permissions, reqNS, needWrite) {
			return http.StatusForbidden, "JWT lacks required permission for the requested namespace."
		}
	}
	return http.StatusOK, ""
}

type jwtHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type jwtClaims struct {
	Iss         string          `json:"iss"`
	Sub         string          `json:"sub"`
	Aud         json.RawMessage `json:"aud"`
	Exp         int64           `json:"exp"`
	Nbf         int64           `json:"nbf"`
	Permissions []string        `json:"permissions"`
}

func (a *jwtAuthorizer) verifyToken(ctx context.Context, token string) (*jwtClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("malformed JWT")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("invalid JWT header encoding")
	}
	var hdr jwtHeader
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return nil, errors.New("invalid JWT header JSON")
	}
	if hdr.Alg != "RS256" && hdr.Alg != "ES256" {
		return nil, fmt.Errorf("unsupported JWT algorithm %q", hdr.Alg)
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("invalid JWT claims encoding")
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errors.New("invalid JWT signature encoding")
	}

	pubKey, err := a.lookupKey(ctx, hdr.Kid)
	if err != nil {
		return nil, err
	}
	if err := verifySignature(hdr.Alg, pubKey, []byte(parts[0]+"."+parts[1]), sigBytes); err != nil {
		return nil, err
	}

	var claims jwtClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, errors.New("invalid JWT claims JSON")
	}
	now := time.Now().Unix()
	const skew = 30
	if claims.Exp == 0 || now-skew >= claims.Exp {
		return nil, errors.New("JWT is expired")
	}
	if claims.Nbf > 0 && now+skew < claims.Nbf {
		return nil, errors.New("JWT is not yet valid")
	}
	if a.issuer != "" && strings.TrimRight(claims.Iss, "/") != a.issuer {
		return nil, errors.New("JWT issuer mismatch")
	}
	if a.audience != "" && !matchesAudience(claims.Aud, a.audience) {
		return nil, errors.New("JWT audience mismatch")
	}
	return &claims, nil
}

func (a *jwtAuthorizer) lookupKey(ctx context.Context, kid string) (crypto.PublicKey, error) {
	a.mu.RLock()
	fresh := time.Since(a.fetchedAt) < 5*time.Minute
	key, found := a.selectKeyLocked(kid)
	a.mu.RUnlock()
	if fresh && found {
		return key, nil
	}

	if err := a.refreshJWKS(ctx); err != nil {
		return nil, err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	key, found = a.selectKeyLocked(kid)
	if !found {
		return nil, fmt.Errorf("signing key %q not found in JWKS", kid)
	}
	return key, nil
}

func (a *jwtAuthorizer) selectKeyLocked(kid string) (crypto.PublicKey, bool) {
	if len(a.keys) == 0 {
		return nil, false
	}
	if kid != "" {
		k, ok := a.keys[kid]
		return k, ok
	}
	if len(a.keys) == 1 {
		for _, k := range a.keys {
			return k, true
		}
	}
	return nil, false
}

func (a *jwtAuthorizer) refreshJWKS(ctx context.Context) error {
	jwksURL := a.jwksURL
	if jwksURL == "" {
		discovered, err := a.discoverJWKSURL(ctx)
		if err != nil {
			return err
		}
		jwksURL = discovered
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return err
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("fetch JWKS: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch JWKS: HTTP %d", resp.StatusCode)
	}

	var doc struct {
		Keys []jwkEntry `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return fmt.Errorf("decode JWKS: %w", err)
	}
	parsed := make(map[string]crypto.PublicKey, len(doc.Keys))
	for _, entry := range doc.Keys {
		pub, err := entry.toPublicKey()
		if err != nil {
			continue
		}
		parsed[entry.Kid] = pub
	}
	a.mu.Lock()
	a.keys = parsed
	a.jwksURL = jwksURL
	a.fetchedAt = time.Now()
	a.mu.Unlock()
	return nil
}

func (a *jwtAuthorizer) discoverJWKSURL(ctx context.Context) (string, error) {
	url := strings.TrimRight(a.issuer, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch OIDC discovery: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var meta struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil || meta.JWKSURI == "" {
		return "", errors.New("OIDC discovery missing jwks_uri")
	}
	return meta.JWKSURI, nil
}

type jwkEntry struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func (j jwkEntry) toPublicKey() (crypto.PublicKey, error) {
	switch j.Kty {
	case "RSA":
		nBytes, err := base64.RawURLEncoding.DecodeString(j.N)
		if err != nil {
			return nil, err
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(j.E)
		if err != nil {
			return nil, err
		}
		e := 0
		for _, b := range eBytes {
			e = (e << 8) | int(b)
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: e}, nil
	case "EC":
		if j.Crv != "P-256" {
			return nil, fmt.Errorf("unsupported curve %q", j.Crv)
		}
		xBytes, err := base64.RawURLEncoding.DecodeString(j.X)
		if err != nil {
			return nil, err
		}
		yBytes, err := base64.RawURLEncoding.DecodeString(j.Y)
		if err != nil {
			return nil, err
		}
		return &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}, nil
	default:
		return nil, fmt.Errorf("unsupported JWK key type %q", j.Kty)
	}
}

func verifySignature(alg string, pub crypto.PublicKey, signingInput, sig []byte) error {
	digest := sha256.Sum256(signingInput)
	switch alg {
	case "RS256":
		rsaPub, ok := pub.(*rsa.PublicKey)
		if !ok {
			return errors.New("JWT algorithm RS256 requires RSA public key")
		}
		if err := rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, digest[:], sig); err != nil {
			return errors.New("invalid RS256 signature")
		}
		return nil
	case "ES256":
		ecPub, ok := pub.(*ecdsa.PublicKey)
		if !ok {
			return errors.New("JWT algorithm ES256 requires ECDSA public key")
		}
		if len(sig) != 64 {
			return errors.New("invalid ES256 signature length")
		}
		r := new(big.Int).SetBytes(sig[:32])
		s := new(big.Int).SetBytes(sig[32:])
		if !ecdsa.Verify(ecPub, digest[:], r, s) {
			return errors.New("invalid ES256 signature")
		}
		return nil
	default:
		return fmt.Errorf("unsupported JWT algorithm %q", alg)
	}
}

func matchesAudience(raw json.RawMessage, want string) bool {
	if len(raw) == 0 {
		return false
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return single == want
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		for _, item := range list {
			if item == want {
				return true
			}
		}
	}
	return false
}

func hasNamespacePermission(perms []string, namespace string, needWrite bool) bool {
	for _, p := range perms {
		switch p {
		case namespace + ":admin", namespace + ":write":
			return true
		case namespace + ":read":
			if !needWrite {
				return true
			}
		}
	}
	return false
}
