package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/app"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase1"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase2"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase3"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase4"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase6"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase7"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/modules/phase8"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/clispec"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/db"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/kv"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/storage"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/web"
)

const statusTaobaoRebootBody = "HealthCheckController can not found META-INF/resources/status.taobao, please check app status.; server maybe in rebooting..."

var shuttingDown atomic.Bool

type RuntimeEnvConfig struct {
	PublicBaseURL         string
	Version               string
	ExecutorLauncher      string
	ExtraCliSpecsJSON     string
	SecretMasterKey       string
	SecretPreviousKeysCSV string
	JWTSecret             string
	JWTPreviousSecretsCSV string
	MySQLDSN              string
	RedisAddr             string
	RedisPassword         string
	RedisDB               int
	S3Endpoint            string
	S3PublicEndpoint      string
	S3Region              string
	S3AccessKeyID         string
	S3SecretAccessKey     string
}

func envOrLegacy(primary, legacy string) string {
	if v := strings.TrimSpace(os.Getenv(primary)); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv(legacy))
}

func envRawOrLegacy(primary, legacy string) string {
	if v, ok := os.LookupEnv(primary); ok && v != "" {
		return v
	}
	return os.Getenv(legacy)
}

func RuntimeEnvFromOS() RuntimeEnvConfig {
	redisDB, _ := strconv.Atoi(envOrLegacy("SQUADFORGE_REDIS_DB", "AUTOWONDER_REDIS_DB"))
	return RuntimeEnvConfig{
		PublicBaseURL:         envOrLegacy("SQUADFORGE_PUBLIC_BASE_URL", "AUTOWONDER_PUBLIC_BASE_URL"),
		Version:               envOrLegacy("SQUADFORGE_VERSION", "AUTOWONDER_VERSION"),
		ExecutorLauncher:      envOrLegacy("SQUADFORGE_EXECUTOR_LAUNCHER", "AUTOWONDER_EXECUTOR_LAUNCHER"),
		ExtraCliSpecsJSON:     envOrLegacy("SQUADFORGE_EXTRA_CLI_SPECS_JSON", "AUTOWONDER_EXTRA_CLI_SPECS_JSON"),
		SecretMasterKey:       envOrLegacy("SQUADFORGE_SECRET_MASTER_KEY", "AUTOWONDER_SECRET_MASTER_KEY"),
		SecretPreviousKeysCSV: envOrLegacy("SQUADFORGE_SECRET_PREVIOUS_KEYS", "AUTOWONDER_SECRET_PREVIOUS_KEYS"),
		JWTSecret:             envOrLegacy("SQUADFORGE_JWT_SECRET", "AUTOWONDER_JWT_SECRET"),
		JWTPreviousSecretsCSV: envOrLegacy("SQUADFORGE_JWT_PREVIOUS_SECRETS", "AUTOWONDER_JWT_PREVIOUS_SECRETS"),
		MySQLDSN:              envOrLegacy("SQUADFORGE_MYSQL_DSN", "AUTOWONDER_MYSQL_DSN"),
		RedisAddr:             envOrLegacy("SQUADFORGE_REDIS_ADDR", "AUTOWONDER_REDIS_ADDR"),
		RedisPassword:         envRawOrLegacy("SQUADFORGE_REDIS_PASSWORD", "AUTOWONDER_REDIS_PASSWORD"),
		RedisDB:               redisDB,
		S3Endpoint:            envOrLegacy("SQUADFORGE_S3_ENDPOINT", "AUTOWONDER_S3_ENDPOINT"),
		S3PublicEndpoint:      envOrLegacy("SQUADFORGE_S3_PUBLIC_ENDPOINT", "AUTOWONDER_S3_PUBLIC_ENDPOINT"),
		S3Region:              envOrLegacy("SQUADFORGE_S3_REGION", "AUTOWONDER_S3_REGION"),
		S3AccessKeyID:         strings.TrimSpace(os.Getenv("S3_ACCESS_KEY_ID")),
		S3SecretAccessKey:     strings.TrimSpace(os.Getenv("S3_ACCESS_KEY_SECRET")),
	}
}

type persistedStandaloneSecrets struct {
	SecretMasterKey   string `json:"secretMasterKey"`
	JWTSecret         string `json:"jwtSecret"`
	S3AccessKeyID     string `json:"s3AccessKeyId,omitempty"`
	S3SecretAccessKey string `json:"s3SecretAccessKey,omitempty"`
	GeneratedAt       string `json:"generatedAt"`
}

func loadOrCreateStandaloneSecrets(dataDir string) (persistedStandaloneSecrets, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return persistedStandaloneSecrets{}, fmt.Errorf("create standalone data dir: %w", err)
	}
	secretPath := filepath.Join(dataDir, "instance-secrets.json")
	var existing persistedStandaloneSecrets
	hasValidCore := false
	if raw, err := os.ReadFile(secretPath); err == nil {
		if jErr := json.Unmarshal(raw, &existing); jErr == nil {
			if !crypto.IsKnownInsecureMasterKey(existing.SecretMasterKey) && !jwt.IsKnownInsecureJWTSecret(existing.JWTSecret) {
				if existing.S3AccessKeyID != "" && existing.S3SecretAccessKey != "" {
					return existing, nil
				}
				hasValidCore = true
			}
		}
	}
	mk := existing.SecretMasterKey
	js := existing.JWTSecret
	var err error
	if !hasValidCore {
		mk, err = crypto.GenerateMasterKeyBase64()
		if err != nil {
			return persistedStandaloneSecrets{}, fmt.Errorf("generate standalone master key: %w", err)
		}
		js, err = jwt.GenerateSecretHex()
		if err != nil {
			return persistedStandaloneSecrets{}, fmt.Errorf("generate standalone jwt secret: %w", err)
		}
	}
	s3AK := existing.S3AccessKeyID
	if s3AK == "" {
		akHex, akErr := jwt.GenerateSecretHex()
		if akErr != nil {
			return persistedStandaloneSecrets{}, fmt.Errorf("generate standalone s3 access key: %w", akErr)
		}
		s3AK = "sflocal_" + akHex[:24]
	}
	s3SK := existing.S3SecretAccessKey
	if s3SK == "" {
		s3SK, err = jwt.GenerateSecretHex()
		if err != nil {
			return persistedStandaloneSecrets{}, fmt.Errorf("generate standalone s3 secret key: %w", err)
		}
	}
	fresh := persistedStandaloneSecrets{
		SecretMasterKey:   mk,
		JWTSecret:         js,
		S3AccessKeyID:     s3AK,
		S3SecretAccessKey: s3SK,
		GeneratedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	encoded, err := json.MarshalIndent(fresh, "", "  ")
	if err != nil {
		return persistedStandaloneSecrets{}, err
	}
	tmpPath := secretPath + ".tmp"
	if err := os.WriteFile(tmpPath, encoded, 0o600); err != nil {
		return persistedStandaloneSecrets{}, fmt.Errorf("write standalone secrets file: %w", err)
	}
	if err := os.Rename(tmpPath, secretPath); err != nil {
		_ = os.Remove(tmpPath)
		return persistedStandaloneSecrets{}, fmt.Errorf("commit standalone secrets file: %w", err)
	}
	return fresh, nil
}

func buildServerRegistry(d *app.Deps) *registry.Registry {
	reg := registry.New()
	reg.Handle(
		registry.RouteMeta{
			LedgerID: "controller.HealthCheckController.getStatus:ANY:/checkpreload.htm",
			Phase:    1,
			Method:   "ANY",
			Path:     "/checkpreload.htm",
		},
		"/checkpreload.htm",
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("success"))
		},
	)
	reg.Handle(
		registry.RouteMeta{
			LedgerID: "controller.HealthCheckController.statusTaobao:ANY:/status.taobao",
			Phase:    1,
			Method:   "ANY",
			Path:     "/status.taobao",
		},
		"/status.taobao",
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			if shuttingDown.Load() {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(statusTaobaoRebootBody))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("success"))
		},
	)

	phase1.Register(reg, d)
	phase2.Register(reg, d)
	phase3.Register(reg, d)
	phase4.Register(reg, d)
	phase6.Register(reg, d)
	phase7.Register(reg, d)
	phase8.Register(reg, d)
	reg.SetFallback(web.NewSPAHandler())
	return reg
}

func initRuntimeDepsWithEnv(addr, dataDir string, standalone bool, envCfg RuntimeEnvConfig) (*app.Deps, *storage.LocalSigV4Storage, error) {
	publicBase := envCfg.PublicBaseURL
	if publicBase == "" {
		publicBase = "http://" + addr
	}
	cfg := app.DefaultConfig(publicBase)
	if envCfg.Version != "" {
		cfg.Version = envCfg.Version
	}
	if launcher := strings.ToLower(envCfg.ExecutorLauncher); launcher == "rust" || launcher == "npm" {
		cfg.ExecutorLauncher = launcher
	}
	if envCfg.ExtraCliSpecsJSON != "" {
		if err := clispec.DefaultRegistry().RegisterFromJSON(envCfg.ExtraCliSpecsJSON); err != nil {
			return nil, nil, fmt.Errorf("parse SQUADFORGE_EXTRA_CLI_SPECS_JSON failed: %w", err)
		}
	}

	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, nil, err
	}

	var standaloneS3AK, standaloneS3SK string
	masterKey := envCfg.SecretMasterKey
	jwtSecret := envCfg.JWTSecret
	if !standalone {
		if masterKey == "" || crypto.IsKnownInsecureMasterKey(masterKey) {
			return nil, nil, errors.New("production startup aborted: SQUADFORGE_SECRET_MASTER_KEY must be a non-default 32-byte Base64 master key when --standalone=false")
		}
		if jwtSecret == "" || jwt.IsKnownInsecureJWTSecret(jwtSecret) {
			return nil, nil, errors.New("production startup aborted: SQUADFORGE_JWT_SECRET must be a non-default >=32-byte secret when --standalone=false")
		}
		if envCfg.MySQLDSN == "" {
			return nil, nil, errors.New("production startup aborted: SQUADFORGE_MYSQL_DSN is required when --standalone=false")
		}
		if envCfg.RedisAddr == "" {
			return nil, nil, errors.New("production startup aborted: SQUADFORGE_REDIS_ADDR is required when --standalone=false")
		}
		if envCfg.S3Endpoint == "" || envCfg.S3AccessKeyID == "" || envCfg.S3SecretAccessKey == "" {
			return nil, nil, errors.New("production startup aborted: SQUADFORGE_S3_ENDPOINT, S3_ACCESS_KEY_ID, and S3_ACCESS_KEY_SECRET are required when --standalone=false")
		}
	} else {
		persisted, err := loadOrCreateStandaloneSecrets(dataDir)
		if err != nil {
			return nil, nil, err
		}
		standaloneS3AK = persisted.S3AccessKeyID
		standaloneS3SK = persisted.S3SecretAccessKey
		if masterKey == "" {
			masterKey = persisted.SecretMasterKey
		} else if crypto.IsKnownInsecureMasterKey(masterKey) {
			return nil, nil, errors.New("SQUADFORGE_SECRET_MASTER_KEY rejected: insecure/demo master key is forbidden")
		}
		if jwtSecret == "" {
			jwtSecret = persisted.JWTSecret
		} else if jwt.IsKnownInsecureJWTSecret(jwtSecret) {
			return nil, nil, errors.New("SQUADFORGE_JWT_SECRET rejected: insecure/demo JWT secret is forbidden")
		}
	}

	prevMasterKeys := crypto.ParseBase64KeyList(envCfg.SecretPreviousKeysCSV)
	sc, err := crypto.NewSecretCryptoWithRotation(masterKey, prevMasterKeys...)
	if err != nil {
		return nil, nil, err
	}

	prevJWTSecrets := jwt.ParseSecretList(envCfg.JWTPreviousSecretsCSV)
	jwtSvc, err := jwt.NewServiceWithRotation(jwtSecret, prevJWTSecrets, 7200, 31536000)
	if err != nil {
		return nil, nil, err
	}

	var store *db.Store
	if !standalone {
		store, err = db.OpenMySQL(envCfg.MySQLDSN, 50, 5)
		if err == nil {
			pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err = store.DB.PingContext(pingCtx)
			cancel()
			if err != nil {
				_ = store.Close()
			}
		}
	} else if envCfg.MySQLDSN != "" {
		store, err = db.OpenMySQL(envCfg.MySQLDSN, 50, 5)
	} else {
		sqlitePath := filepath.Join(dataDir, "squadforge.db")
		legacySQLitePath := filepath.Join(dataDir, "autowonder.db")
		if _, statErr := os.Stat(sqlitePath); os.IsNotExist(statErr) {
			if _, legErr := os.Stat(legacySQLitePath); legErr == nil {
				sqlitePath = legacySQLitePath
			}
		}
		store, err = db.OpenSQLite("file:" + filepath.ToSlash(sqlitePath) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	}
	if err != nil {
		return nil, nil, fmt.Errorf("open database failed: %w", err)
	}

	var kvStore kv.Store
	if !standalone || envCfg.RedisAddr != "" {
		rs, rErr := kv.NewRedisStore(kv.RedisConfig{
			Addr:     envCfg.RedisAddr,
			Password: envCfg.RedisPassword,
			DB:       envCfg.RedisDB,
		})
		if rErr != nil {
			_ = store.Close()
			return nil, nil, fmt.Errorf("open shared redis kv failed: %w", rErr)
		}
		kvStore = rs
	} else {
		kvStore = kv.NewMemoryStore()
	}

	var objStorage storage.ObjectStorage
	var localObj *storage.LocalSigV4Storage
	if !standalone || envCfg.S3Endpoint != "" {
		s3Obj, sErr := storage.NewS3SigV4Storage(storage.S3Config{
			Endpoint:        envCfg.S3Endpoint,
			PublicEndpoint:  envCfg.S3PublicEndpoint,
			Region:          envCfg.S3Region,
			AccessKeyID:     envCfg.S3AccessKeyID,
			SecretAccessKey: envCfg.S3SecretAccessKey,
		})
		if sErr == nil {
			pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			sErr = s3Obj.Ping(pingCtx)
			cancel()
		}
		if sErr != nil {
			_ = kvStore.Close()
			_ = store.Close()
			return nil, nil, fmt.Errorf("open shared s3 object storage failed: %w", sErr)
		}
		objStorage = s3Obj
	} else {
		localAK := envCfg.S3AccessKeyID
		if localAK == "" {
			localAK = standaloneS3AK
		}
		localSK := envCfg.S3SecretAccessKey
		if localSK == "" {
			localSK = standaloneS3SK
		}
		localObj, err = storage.NewLocalSigV4Storage(
			filepath.Join(dataDir, "s3"),
			cfg.PublicBaseURL,
			localAK,
			localSK,
		)
		if err != nil {
			_ = kvStore.Close()
			_ = store.Close()
			return nil, nil, err
		}
		objStorage = localObj
	}

	deps := &app.Deps{
		Config:  cfg,
		Store:   store,
		KV:      kvStore,
		Storage: objStorage,
		Crypto:  sc,
		JWT:     jwtSvc,
	}
	return deps, localObj, nil
}

func initRuntimeDeps(addr, dataDir string, standalone bool) (*app.Deps, *storage.LocalSigV4Storage, error) {
	return initRuntimeDepsWithEnv(addr, dataDir, standalone, RuntimeEnvFromOS())
}

func main() {
	addr := flag.String("addr", "127.0.0.1:7001", "HTTP listen address")
	dataDir := flag.String("data-dir", "./data", "Local data directory for standalone SQLite and S3 storage")
	standalone := flag.Bool("standalone", true, "Run with embedded SQLite and local SigV4 object storage")
	exportManifest := flag.Bool("export-manifest", false, "Print registered route & MCP parity manifest JSON and exit")
	flag.Parse()

	if *exportManifest {
		dummyKey, _ := crypto.GenerateMasterKeyBase64()
		sc, _ := crypto.NewSecretCrypto(dummyKey)
		dummyJWT, _ := jwt.GenerateSecretHex()
		js, _ := jwt.NewService(dummyJWT, 7200, 31536000)
		reg := buildServerRegistry(&app.Deps{
			Config: app.DefaultConfig("http://127.0.0.1:7001"),
			KV:     kv.NewMemoryStore(),
			Crypto: sc,
			JWT:    js,
		})
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(reg.ExportManifest()); err != nil {
			log.Fatalf("export manifest failed: %v", err)
		}
		return
	}

	deps, localObj, err := initRuntimeDeps(*addr, *dataDir, *standalone)
	if err != nil {
		log.Fatalf("initialize runtime dependencies failed: %v", err)
	}
	defer func() {
		if deps.KV != nil {
			_ = deps.KV.Close()
		}
		if deps.Store != nil {
			_ = deps.Store.Close()
		}
	}()

	ctx := context.Background()
	if err := deps.Store.MigrateAndSeed(ctx); err != nil {
		log.Fatalf("database migration failed: %v", err)
	}
	if err := phase1.EnsurePlatformAdminInitialized(ctx, deps); err != nil {
		log.Fatalf("platform admin bootstrap failed: %v", err)
	}

	reg := buildServerRegistry(deps)
	if localObj != nil {
		reg.MountPrefix("/s3/", localObj)
	}
	reg.MountPrefix("/healthz", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if shuttingDown.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"shutting_down"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))

	jobsCtx, cancelJobs := context.WithCancel(ctx)
	stopJobs := reg.StartJobs(jobsCtx)
	defer func() {
		cancelJobs()
		stopJobs()
	}()

	srv := &http.Server{
		Addr:              *addr,
		Handler:           reg.Handler(),
		ReadHeaderTimeout: 20 * time.Second,
		ReadTimeout:       5 * time.Minute,
		IdleTimeout:       120 * time.Second,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		shuttingDown.Store(true)
		cancelJobs()
		stopJobs()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Printf("squadforge-server starting addr=%s standalone=%v", *addr, *standalone)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "server exited: %v\n", err)
		os.Exit(1)
	}
}
