package jwt

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	jwtv5 "github.com/golang-jwt/jwt/v5"
)

type TokenPayload struct {
	JTI                string `json:"jti,omitempty"`
	UserID             int64  `json:"uid"`
	CurrentWorkspaceID *int64 `json:"workspace,omitempty"`
	IssuedAt           int64  `json:"iat,omitempty"`
	IssuedAtNs         int64  `json:"iat_ns,omitempty"`
}

var lastIssuedNs atomic.Int64

// NextTimestampNs returns a strictly increasing nanosecond timestamp so session revocations
// never race with re-login tokens issued within the same Unix second or OS clock tick.
func NextTimestampNs() int64 {
	now := time.Now().UnixNano()
	for {
		prev := lastIssuedNs.Load()
		next := now
		if next <= prev {
			next = prev + 1
		}
		if lastIssuedNs.CompareAndSwap(prev, next) {
			return next
		}
	}
}

type ExecutionScope struct {
	ConversationID  int64 `json:"subjectId"`
	TurnID          int64 `json:"turnId"`
	DispatchAttempt int   `json:"dispatchAttempt"`
	ExecutorID      int64 `json:"executorId"`
	AgentID         int64 `json:"agentId"`
	AgentVersionID  int64 `json:"agentVersionId"`
}

type ConversationClaims struct {
	UserID         int64
	TenantID       int64
	Purpose        string
	ConversationID int64
	AgentID        int64
	AgentVersionID int64
}

type ConversationTurnClaims struct {
	UserID      int64
	WorkspaceID int64
	Purpose     string
	Scope       ExecutionScope
	WorkitemID  *int64
}

type hmacKey struct {
	secret []byte
	method jwtv5.SigningMethod
}

var knownDemoJWTSecrets = map[string]bool{
	"autowonder-next-default-jwt-secret-key-2026!":    true,
	"autowonder-next-production-jwt-secret-key-2026!": true,
	"autowonder-manifest-export-dummy-jwt-key-32b!":   true,
	"0123456789abcdef0123456789abcdef":                true,
	"changeme-changeme-changeme-changeme":             true,
}

func buildHMACKey(secret string) (hmacKey, error) {
	key := []byte(secret)
	if len(key) < 32 {
		return hmacKey{}, errors.New("jwt secret must be at least 32 bytes (256 bits)")
	}
	var method jwtv5.SigningMethod
	switch {
	case len(key) >= 64:
		method = jwtv5.SigningMethodHS512
	case len(key) >= 48:
		method = jwtv5.SigningMethodHS384
	default:
		method = jwtv5.SigningMethodHS256
	}
	copied := make([]byte, len(key))
	copy(copied, key)
	return hmacKey{secret: copied, method: method}, nil
}

// IsKnownInsecureJWTSecret detects short, repeated-byte, or hardcoded demo JWT secrets.
func IsKnownInsecureJWTSecret(secret string) bool {
	trimmed := strings.TrimSpace(secret)
	if len(trimmed) < 32 {
		return true
	}
	if knownDemoJWTSecrets[trimmed] {
		return true
	}
	allSame := true
	for i := 1; i < len(trimmed); i++ {
		if trimmed[i] != trimmed[0] {
			allSame = false
			break
		}
	}
	return allSame
}

// GenerateSecretHex generates a 256-bit cryptographically random secret rendered as 64 hex bytes.
func GenerateSecretHex() (string, error) {
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// ParseSecretList splits comma-separated previous JWT secrets (`AUTOWONDER_JWT_PREVIOUS_SECRETS`).
func ParseSecretList(csv string) []string {
	var out []string
	for _, part := range strings.Split(csv, ",") {
		if t := strings.TrimSpace(part); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// Service implements AutoWonder's JwtService contract (matching JJWT Keys.hmacShaKeyFor algorithm selection)
// with zero-downtime key rotation support (`previousSecrets` accepted during verification only).
type Service struct {
	primary    hmacKey
	fallbacks  []hmacKey
	accessTTL  time.Duration
	refreshTTL time.Duration
}

func NewService(secret string, accessTTLSeconds, refreshTTLSeconds int64) (*Service, error) {
	return NewServiceWithRotation(secret, nil, accessTTLSeconds, refreshTTLSeconds)
}

func NewServiceWithRotation(primarySecret string, previousSecrets []string, accessTTLSeconds, refreshTTLSeconds int64) (*Service, error) {
	primary, err := buildHMACKey(primarySecret)
	if err != nil {
		return nil, err
	}
	fallbacks := make([]hmacKey, 0, len(previousSecrets))
	for _, prev := range previousSecrets {
		if prev == "" || prev == primarySecret {
			continue
		}
		fk, err := buildHMACKey(prev)
		if err != nil {
			return nil, fmt.Errorf("previous jwt secret invalid: %w", err)
		}
		fallbacks = append(fallbacks, fk)
	}
	if accessTTLSeconds <= 0 {
		accessTTLSeconds = 7200
	}
	if refreshTTLSeconds <= 0 {
		refreshTTLSeconds = 31536000
	}
	return &Service{
		primary:    primary,
		fallbacks:  fallbacks,
		accessTTL:  time.Duration(accessTTLSeconds) * time.Second,
		refreshTTL: time.Duration(refreshTTLSeconds) * time.Second,
	}, nil
}

func (s *Service) AccessTTLSeconds() int64  { return int64(s.accessTTL.Seconds()) }
func (s *Service) RefreshTTLSeconds() int64 { return int64(s.refreshTTL.Seconds()) }

func (s *Service) SignAccess(p TokenPayload) (string, error) {
	now := time.Now()
	iatNs := NextTimestampNs()
	claims := jwtv5.MapClaims{
		"sub":    strconv.FormatInt(p.UserID, 10),
		"uid":    p.UserID,
		"typ":    "access",
		"iat":    now.Unix(),
		"iat_ns": iatNs,
		"exp":    now.Add(s.accessTTL).Unix(),
	}
	if p.JTI != "" {
		claims["jti"] = p.JTI
	}
	if p.CurrentWorkspaceID != nil {
		claims["workspace"] = *p.CurrentWorkspaceID
	}
	return jwtv5.NewWithClaims(s.primary.method, claims).SignedString(s.primary.secret)
}

func (s *Service) Parse(tokenStr string) (TokenPayload, error) {
	claims, err := s.parseClaims(tokenStr)
	if err != nil {
		return TokenPayload{}, err
	}
	// Reject any purpose-scoped, dispatch-scoped, or conversation-scoped token from being used as a user login session.
	if purposeVal, hasPurpose := claims["purpose"]; hasPurpose && strings.TrimSpace(fmt.Sprint(purposeVal)) != "" {
		return TokenPayload{}, errors.New("purpose-scoped token cannot authenticate user sessions")
	}
	if _, hasSubID := claims["subjectId"]; hasSubID {
		return TokenPayload{}, errors.New("scoped subject token cannot authenticate user sessions")
	}
	if _, hasTurnID := claims["turnId"]; hasTurnID {
		return TokenPayload{}, errors.New("conversation turn token cannot authenticate user sessions")
	}
	if typVal, hasTyp := claims["typ"]; hasTyp && fmt.Sprint(typVal) != "access" {
		return TokenPayload{}, errors.New("invalid session token type")
	}
	uid, err := requireInt64(claims, "uid")
	if err != nil {
		return TokenPayload{}, err
	}
	var wsPtr *int64
	if ws, ok := optionalInt64(claims, "workspace"); ok {
		wsPtr = &ws
	}
	iat, _ := optionalInt64(claims, "iat")
	iatNs, hasNs := optionalInt64(claims, "iat_ns")
	if !hasNs && iat > 0 {
		iatNs = iat * 1_000_000_000
	}
	jti, _ := claims["jti"].(string)
	return TokenPayload{
		JTI:                jti,
		UserID:             uid,
		CurrentWorkspaceID: wsPtr,
		IssuedAt:           iat,
		IssuedAtNs:         iatNs,
	}, nil
}

func (s *Service) SignScoped(userID, tenantID int64, purpose string, subjectID, ttlSeconds int64) (string, error) {
	now := time.Now()
	claims := jwtv5.MapClaims{
		"sub":       strconv.FormatInt(userID, 10),
		"uid":       userID,
		"workspace": tenantID,
		"purpose":   purpose,
		"subjectId": subjectID,
		"iat":       now.Unix(),
		"exp":       now.Add(time.Duration(ttlSeconds) * time.Second).Unix(),
	}
	return jwtv5.NewWithClaims(s.primary.method, claims).SignedString(s.primary.secret)
}

func (s *Service) ParseScoped(tokenStr string) (uid, workspace int64, purpose string, subjectID int64, err error) {
	claims, err := s.parseClaims(tokenStr)
	if err != nil {
		return 0, 0, "", 0, err
	}
	uid, err = requireInt64(claims, "uid")
	if err != nil {
		return
	}
	workspace, err = requireInt64(claims, "workspace")
	if err != nil {
		return
	}
	subjectID, err = requireInt64(claims, "subjectId")
	if err != nil {
		return
	}
	purpose, ok := claims["purpose"].(string)
	if !ok || purpose == "" {
		return 0, 0, "", 0, errors.New("claim purpose is missing")
	}
	return uid, workspace, purpose, subjectID, nil
}

func (s *Service) SignConversation(userID, tenantID int64, purpose string, conversationID, agentID, agentVersionID, ttlSeconds int64) (string, error) {
	now := time.Now()
	claims := jwtv5.MapClaims{
		"sub":            strconv.FormatInt(userID, 10),
		"uid":            userID,
		"workspace":      tenantID,
		"purpose":        purpose,
		"subjectId":      conversationID,
		"agentId":        agentID,
		"agentVersionId": agentVersionID,
		"iat":            now.Unix(),
		"exp":            now.Add(time.Duration(ttlSeconds) * time.Second).Unix(),
	}
	return jwtv5.NewWithClaims(s.primary.method, claims).SignedString(s.primary.secret)
}

func (s *Service) ParseConversation(tokenStr string) (ConversationClaims, error) {
	claims, err := s.parseClaims(tokenStr)
	if err != nil {
		return ConversationClaims{}, err
	}
	purpose, ok := claims["purpose"].(string)
	if !ok || purpose == "" {
		return ConversationClaims{}, errors.New("claim purpose is missing")
	}
	uid, err := requireInt64(claims, "uid")
	if err != nil {
		return ConversationClaims{}, err
	}
	ws, err := requireInt64(claims, "workspace")
	if err != nil {
		return ConversationClaims{}, err
	}
	subID, err := requireInt64(claims, "subjectId")
	if err != nil {
		return ConversationClaims{}, err
	}
	agID, err := requireInt64(claims, "agentId")
	if err != nil {
		return ConversationClaims{}, err
	}
	agVerID, err := requireInt64(claims, "agentVersionId")
	if err != nil {
		return ConversationClaims{}, err
	}
	return ConversationClaims{
		UserID:         uid,
		TenantID:       ws,
		Purpose:        purpose,
		ConversationID: subID,
		AgentID:        agID,
		AgentVersionID: agVerID,
	}, nil
}

func (s *Service) SignConversationTurn(userID, workspaceID int64, purpose string, scope ExecutionScope, workitemID *int64, ttlSeconds int64) (string, error) {
	now := time.Now()
	claims := jwtv5.MapClaims{
		"sub":             strconv.FormatInt(userID, 10),
		"uid":             userID,
		"workspace":       workspaceID,
		"purpose":         purpose,
		"subjectId":       scope.ConversationID,
		"turnId":          scope.TurnID,
		"dispatchAttempt": scope.DispatchAttempt,
		"executorId":      scope.ExecutorID,
		"agentId":         scope.AgentID,
		"agentVersionId":  scope.AgentVersionID,
		"iat":             now.Unix(),
		"exp":             now.Add(time.Duration(ttlSeconds) * time.Second).Unix(),
	}
	if workitemID != nil {
		claims["workitemId"] = *workitemID
	}
	return jwtv5.NewWithClaims(s.primary.method, claims).SignedString(s.primary.secret)
}

func (s *Service) ParseConversationTurn(tokenStr string) (ConversationTurnClaims, error) {
	claims, err := s.parseClaims(tokenStr)
	if err != nil {
		return ConversationTurnClaims{}, err
	}
	uid, err := requireInt64(claims, "uid")
	if err != nil {
		return ConversationTurnClaims{}, err
	}
	ws, err := requireInt64(claims, "workspace")
	if err != nil {
		return ConversationTurnClaims{}, err
	}
	subID, err := requireInt64(claims, "subjectId")
	if err != nil {
		return ConversationTurnClaims{}, err
	}
	turnID, err := requireInt64(claims, "turnId")
	if err != nil {
		return ConversationTurnClaims{}, err
	}
	attempt, err := requireInt64(claims, "dispatchAttempt")
	if err != nil {
		return ConversationTurnClaims{}, err
	}
	execID, err := requireInt64(claims, "executorId")
	if err != nil {
		return ConversationTurnClaims{}, err
	}
	agID, err := requireInt64(claims, "agentId")
	if err != nil {
		return ConversationTurnClaims{}, err
	}
	agVerID, err := requireInt64(claims, "agentVersionId")
	if err != nil {
		return ConversationTurnClaims{}, err
	}
	purpose, _ := claims["purpose"].(string)
	var wiPtr *int64
	if wi, ok := optionalInt64(claims, "workitemId"); ok {
		wiPtr = &wi
	}
	return ConversationTurnClaims{
		UserID:      uid,
		WorkspaceID: ws,
		Purpose:     purpose,
		Scope: ExecutionScope{
			ConversationID:  subID,
			TurnID:          turnID,
			DispatchAttempt: int(attempt),
			ExecutorID:      execID,
			AgentID:         agID,
			AgentVersionID:  agVerID,
		},
		WorkitemID: wiPtr,
	}, nil
}

func (s *Service) SignUserPurpose(userID int64, purpose string, ttlSeconds int64) (string, error) {
	now := time.Now()
	claims := jwtv5.MapClaims{
		"sub":     strconv.FormatInt(userID, 10),
		"uid":     userID,
		"purpose": purpose,
		"iat":     now.Unix(),
		"exp":     now.Add(time.Duration(ttlSeconds) * time.Second).Unix(),
	}
	return jwtv5.NewWithClaims(s.primary.method, claims).SignedString(s.primary.secret)
}

func (s *Service) ParseUserPurpose(tokenStr string) (uid int64, purpose string, exp int64, err error) {
	claims, err := s.parseClaims(tokenStr)
	if err != nil {
		return 0, "", 0, err
	}
	uid, err = requireInt64(claims, "uid")
	if err != nil {
		return 0, "", 0, err
	}
	purpose, ok := claims["purpose"].(string)
	if !ok || purpose == "" {
		return 0, "", 0, errors.New("claim purpose is missing")
	}
	expVal, _ := requireInt64(claims, "exp")
	return uid, purpose, expVal, nil
}

func parseWithKey(tokenStr string, k hmacKey) (jwtv5.MapClaims, error) {
	tok, err := jwtv5.Parse(tokenStr, func(t *jwtv5.Token) (any, error) {
		if _, ok := t.Method.(*jwtv5.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return k.secret, nil
	}, jwtv5.WithJSONNumber())
	if err != nil || !tok.Valid {
		return nil, fmt.Errorf("invalid token: %w", err)
	}
	mc, ok := tok.Claims.(jwtv5.MapClaims)
	if !ok {
		return nil, errors.New("invalid claims map")
	}
	return mc, nil
}

func (s *Service) parseClaims(tokenStr string) (jwtv5.MapClaims, error) {
	mc, err := parseWithKey(tokenStr, s.primary)
	if err == nil {
		return mc, nil
	}
	for _, fk := range s.fallbacks {
		if mcFb, fbErr := parseWithKey(tokenStr, fk); fbErr == nil {
			return mcFb, nil
		}
	}
	return nil, err
}

func optionalInt64(claims jwtv5.MapClaims, name string) (int64, bool) {
	raw, exists := claims[name]
	if !exists || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case int64:
		return v, true
	case float64:
		return int64(v), true
	case interface{ Int64() (int64, error) }:
		n, err := v.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(v, 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func requireInt64(claims jwtv5.MapClaims, name string) (int64, error) {
	n, ok := optionalInt64(claims, name)
	if !ok {
		return 0, fmt.Errorf("claim %s is missing", name)
	}
	return n, nil
}
