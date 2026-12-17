package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
)

func TestProductionStartupFailsFastOnMissingOrInsecureConfig(t *testing.T) {
	validMaster, err := crypto.GenerateMasterKeyBase64()
	if err != nil {
		t.Fatalf("generate master key: %v", err)
	}
	validJWT, err := jwt.GenerateSecretHex()
	if err != nil {
		t.Fatalf("generate jwt secret: %v", err)
	}

	cases := []struct {
		name    string
		env     RuntimeEnvConfig
		wantSub string
	}{
		{
			name:    "missing_master_key",
			env:     RuntimeEnvConfig{JWTSecret: validJWT},
			wantSub: "SQUADFORGE_SECRET_MASTER_KEY",
		},
		{
			name: "demo_master_key_rejected",
			env: RuntimeEnvConfig{
				SecretMasterKey: "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
				JWTSecret:       validJWT,
			},
			wantSub: "SQUADFORGE_SECRET_MASTER_KEY",
		},
		{
			name: "demo_jwt_secret_rejected",
			env: RuntimeEnvConfig{
				SecretMasterKey: validMaster,
				JWTSecret:       "autowonder-next-default-jwt-secret-key-2026!",
			},
			wantSub: "SQUADFORGE_JWT_SECRET",
		},
		{
			name: "missing_mysql_dsn",
			env: RuntimeEnvConfig{
				SecretMasterKey: validMaster,
				JWTSecret:       validJWT,
			},
			wantSub: "SQUADFORGE_MYSQL_DSN",
		},
		{
			name: "missing_redis_addr",
			env: RuntimeEnvConfig{
				SecretMasterKey: validMaster,
				JWTSecret:       validJWT,
				MySQLDSN:        "squadforge:pass@tcp(127.0.0.1:3306)/squadforge",
			},
			wantSub: "SQUADFORGE_REDIS_ADDR",
		},
		{
			name: "missing_s3_endpoint",
			env: RuntimeEnvConfig{
				SecretMasterKey: validMaster,
				JWTSecret:       validJWT,
				MySQLDSN:        "squadforge:pass@tcp(127.0.0.1:3306)/squadforge",
				RedisAddr:       "127.0.0.1:6379",
			},
			wantSub: "SQUADFORGE_S3_ENDPOINT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := initRuntimeDepsWithEnv("127.0.0.1:7001", t.TempDir(), false, tc.env)
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("expected fail-fast error containing %q, got %v", tc.wantSub, err)
			}
		})
	}
}

func TestStandaloneInstanceSecretPersistenceAndKeyRotation(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()

	// 1. Standalone instance A generates random persisted secrets
	depsA1, _, err := initRuntimeDepsWithEnv("127.0.0.1:7001", dirA, true, RuntimeEnvConfig{})
	if err != nil {
		t.Fatalf("init standalone A1: %v", err)
	}
	cipherV1, err := depsA1.Crypto.Encrypt("llm-provider-api-key-v1")
	if err != nil {
		t.Fatalf("encrypt A1: %v", err)
	}
	tokV1, err := depsA1.JWT.SignAccess(jwt.TokenPayload{UserID: 1001})
	if err != nil {
		t.Fatalf("sign A1: %v", err)
	}
	_ = depsA1.Store.Close()

	// Restarting instance A on the same dataDir must preserve persisted secrets
	depsA2, _, err := initRuntimeDepsWithEnv("127.0.0.1:7001", dirA, true, RuntimeEnvConfig{})
	if err != nil {
		t.Fatalf("init standalone A2: %v", err)
	}
	defer depsA2.Store.Close()
	plainA2, err := depsA2.Crypto.Decrypt(cipherV1)
	if err != nil || plainA2 != "llm-provider-api-key-v1" {
		t.Fatalf("expected restarted instance A2 to decrypt A1 secret, got plain=%q err=%v", plainA2, err)
	}
	claimsA2, err := depsA2.JWT.Parse(tokV1)
	if err != nil || claimsA2.UserID != 1001 {
		t.Fatalf("expected restarted instance A2 to verify A1 JWT, got claims=%+v err=%v", claimsA2, err)
	}

	// Separate standalone instance B must NOT share secrets with instance A
	depsB, _, err := initRuntimeDepsWithEnv("127.0.0.1:7002", dirB, true, RuntimeEnvConfig{})
	if err != nil {
		t.Fatalf("init standalone B: %v", err)
	}
	defer depsB.Store.Close()
	if _, err := depsB.Crypto.Decrypt(cipherV1); err == nil {
		t.Fatalf("expected separate standalone instance B to have a distinct master key")
	}
	if _, err := depsB.JWT.Parse(tokV1); err == nil {
		t.Fatalf("expected separate standalone instance B to have a distinct JWT secret")
	}

	// 2. Zero-downtime Master Key & JWT Secret Rotation
	savedRaw, err := os.ReadFile(filepath.Join(dirA, "instance-secrets.json"))
	if err != nil || len(savedRaw) == 0 {
		t.Fatalf("expected persisted instance-secrets.json: %v", err)
	}
	persistedA, err := loadOrCreateStandaloneSecrets(dirA)
	if err != nil {
		t.Fatalf("load persisted secrets: %v", err)
	}
	newMasterV2, _ := crypto.GenerateMasterKeyBase64()
	newJWTV2, _ := jwt.GenerateSecretHex()

	rotatedCrypto, err := crypto.NewSecretCryptoWithRotation(newMasterV2, persistedA.SecretMasterKey)
	if err != nil {
		t.Fatalf("init rotated crypto: %v", err)
	}
	// Old ciphertext decrypts seamlessly while V1 is in previous keys
	if dec, err := rotatedCrypto.Decrypt(cipherV1); err != nil || dec != "llm-provider-api-key-v1" {
		t.Fatalf("rotated decrypt failed: %q %v", dec, err)
	}
	// Reencrypt upgrades V1 ciphertext to V2 so V1 can be retired
	cipherV2, rotated, err := rotatedCrypto.Reencrypt(cipherV1)
	if err != nil || !rotated {
		t.Fatalf("expected Reencrypt to rotate V1 ciphertext, rotated=%v err=%v", rotated, err)
	}
	retiredV1Crypto, err := crypto.NewSecretCrypto(newMasterV2)
	if err != nil {
		t.Fatalf("init V2-only crypto: %v", err)
	}
	if _, err := retiredV1Crypto.Decrypt(cipherV1); err == nil {
		t.Fatalf("expected V1 ciphertext to be rejected after V1 retirement")
	}
	if dec2, err := retiredV1Crypto.Decrypt(cipherV2); err != nil || dec2 != "llm-provider-api-key-v1" {
		t.Fatalf("expected re-encrypted V2 ciphertext to decrypt after V1 retirement: %q %v", dec2, err)
	}

	rotatedJWT, err := jwt.NewServiceWithRotation(newJWTV2, []string{persistedA.JWTSecret}, 7200, 31536000)
	if err != nil {
		t.Fatalf("init rotated jwt: %v", err)
	}
	if parsedOld, err := rotatedJWT.Parse(tokV1); err != nil || parsedOld.UserID != 1001 {
		t.Fatalf("expected rotated JWT service to verify token signed with previous secret: %v", err)
	}
	tokV2, err := rotatedJWT.SignAccess(jwt.TokenPayload{UserID: 2002})
	if err != nil {
		t.Fatalf("sign V2 token: %v", err)
	}
	v2OnlyJWT, _ := jwt.NewService(newJWTV2, 7200, 31536000)
	if parsedNew, err := v2OnlyJWT.Parse(tokV2); err != nil || parsedNew.UserID != 2002 {
		t.Fatalf("expected newly issued token to be signed with primary V2 secret: %v", err)
	}
}

func TestAll36ScheduledJobsLifecycleStartExecuteAndStop(t *testing.T) {
	deps, _, err := initRuntimeDepsWithEnv("127.0.0.1:7001", t.TempDir(), true, RuntimeEnvConfig{})
	if err != nil {
		t.Fatalf("init standalone deps: %v", err)
	}
	defer func() {
		_ = deps.KV.Close()
		_ = deps.Store.Close()
	}()

	ctx := context.Background()
	if err := deps.Store.MigrateAndSeed(ctx); err != nil {
		t.Fatalf("migrate and seed: %v", err)
	}
	if err := phase1.EnsurePlatformAdminInitialized(ctx, deps); err != nil {
		t.Fatalf("admin bootstrap: %v", err)
	}

	reg := buildServerRegistry(deps)
	manifest := reg.ExportManifest()
	if len(manifest.ScheduledJobs) != 36 {
		t.Fatalf("expected 36 registered scheduled jobs, got %d", len(manifest.ScheduledJobs))
	}
	for _, jm := range manifest.ScheduledJobs {
		if !jm.HasRunner || jm.IntervalMs <= 0 {
			t.Fatalf("scheduled job %s missing live runner or interval: %+v", jm.LedgerID, jm)
		}
	}

	// 1. Deterministic one-shot pass over all 36 jobs against real initialized schema
	jobErrs := reg.RunAllJobsOnce(ctx)
	if len(jobErrs) != 36 {
		t.Fatalf("expected 36 job results from RunAllJobsOnce, got %d", len(jobErrs))
	}
	for jobID, jErr := range jobErrs {
		if jErr != nil {
			t.Fatalf("scheduled job %s returned error: %v", jobID, jErr)
		}
	}

	// Verify Phase 1 admission heartbeat side-effects in KV
	if _, ok := deps.KV.Get("metrics:bounded_response:heartbeat"); !ok {
		t.Fatalf("expected job:common.ConversationEventBoundedResponse to populate heartbeat metric")
	}
	if _, ok := deps.KV.Get("metrics:read_admission:heartbeat"); !ok {
		t.Fatalf("expected job:filter.ConversationEventReadAdmissionFilter to populate heartbeat metric")
	}

	// 2. Start live background tickers and verify clean shutdown
	jobsCtx, cancel := context.WithCancel(ctx)
	stopJobs := reg.StartJobs(jobsCtx)
	time.Sleep(1200 * time.Millisecond)
	cancel()
	stopJobs()

	statsAfterStop := reg.JobStats()
	if len(statsAfterStop) != 36 {
		t.Fatalf("expected 36 job stats entries, got %d", len(statsAfterStop))
	}
	var scannerRunsAfterStop int64
	for _, st := range statsAfterStop {
		if st.RunCount < 1 {
			t.Fatalf("expected job %s to have RunCount >= 1, got %d", st.LedgerID, st.RunCount)
		}
		if st.LastError != "" {
			t.Fatalf("expected job %s to have empty LastError, got %q", st.LedgerID, st.LastError)
		}
		if st.LedgerID == "job:scheduledtask.ScheduledTaskScannerLifecycle" {
			scannerRunsAfterStop = st.RunCount
		}
	}
	if scannerRunsAfterStop < 2 {
		t.Fatalf("expected 1s ScheduledTaskScannerLifecycle ticker to run after initial pass, got %d", scannerRunsAfterStop)
	}

	// Confirm stopped ticker no longer advances run count
	time.Sleep(1300 * time.Millisecond)
	for _, st := range reg.JobStats() {
		if st.LedgerID == "job:scheduledtask.ScheduledTaskScannerLifecycle" && st.RunCount != scannerRunsAfterStop {
			t.Fatalf("expected stopped ScheduledTaskScannerLifecycle to stay at %d runs, got %d", scannerRunsAfterStop, st.RunCount)
		}
	}
}
