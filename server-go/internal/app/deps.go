package app

import (
	"context"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/crypto"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/db"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/jwt"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/kv"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/storage"
)

type Config struct {
	Version                   string
	PublicBaseURL             string
	CommunityEdition          bool
	RecommendedRuntimeVersion string
	ExecutorLauncher          string
	ExecutorAutoUpdateEnabled bool
	DefaultBucket             string
	TaskPkgBucket             string
	ArtifactBucket            string
	SkillBucket               string
	BackupBucket              string
	ScheduledTaskEnabled      bool
	ScheduledScannerEnabled   bool
	ScheduledClusterReady     bool
	MemoryDocStoreEnabled     bool
	MemoryLegacyAPIEnabled    bool
	FederationSPEntityID      string
}

func DefaultConfig(publicBaseURL string) Config {
	if publicBaseURL == "" {
		publicBaseURL = "http://127.0.0.1:7001"
	}
	return Config{
		Version:                   "1.4.1",
		PublicBaseURL:             publicBaseURL,
		CommunityEdition:          true,
		RecommendedRuntimeVersion: "0.3.48",
		ExecutorLauncher:          "rust",
		ExecutorAutoUpdateEnabled: true,
		DefaultBucket:             "autowonder-local",
		TaskPkgBucket:             "autowonder-local",
		ArtifactBucket:            "autowonder-local",
		SkillBucket:               "autowonder-local",
		BackupBucket:              "autowonder-local",
		ScheduledTaskEnabled:      true,
		ScheduledScannerEnabled:   true,
		ScheduledClusterReady:     true,
		MemoryDocStoreEnabled:     true,
		MemoryLegacyAPIEnabled:    true,
		FederationSPEntityID:      "autowonder",
	}
}

// Deps bundles shared infrastructure primitives and decoupled cross-domain hooks injected into every module.
type Deps struct {
	Config  Config
	Store   *db.Store
	KV      kv.Store
	Storage storage.ObjectStorage
	Crypto  *crypto.SecretCrypto
	JWT     *jwt.Service

	// Cross-module hooks populated during module registration (eliminating circular imports):
	BuildTaskPackage   func(ctx context.Context, tenantID, workitemID, dispatchID, agentID int64, attempt int, sourceType string) (ossRef, downloadURL, md5Hex, sha256Hex string, sizeBytes int64, err error)
	OnWorkitemAssigned func(ctx context.Context, tenantID, workitemID, agentID int64, sdlcID *int64, sourceType string) (int64, error)
	SendExecutorFrame  func(executorID int64, frame any) bool
	IsExecutorOnline   func(executorID int64) bool
	OnlineExecutorIDs  func(agentID int64) []int64
	BroadcastRealtime  func(tenantID int64, topic string, payload any)
}
