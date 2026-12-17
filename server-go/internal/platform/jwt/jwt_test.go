package jwt

import "testing"

func TestJwtSignAndParseAllTokenTypes(t *testing.T) {
	svc, err := NewService("autowonder-super-secret-jwt-key-minimum-32-bytes!", 7200, 31536000)
	if err != nil {
		t.Fatalf("new jwt service: %v", err)
	}

	wsID := int64(20001)
	tok, err := svc.SignAccess(TokenPayload{
		JTI:                "jti-123",
		UserID:             10001,
		CurrentWorkspaceID: &wsID,
	})
	if err != nil {
		t.Fatalf("sign access: %v", err)
	}
	parsed, err := svc.Parse(tok)
	if err != nil {
		t.Fatalf("parse access: %v", err)
	}
	if parsed.UserID != 10001 || parsed.JTI != "jti-123" || parsed.CurrentWorkspaceID == nil || *parsed.CurrentWorkspaceID != 20001 {
		t.Fatalf("unexpected parsed payload: %+v", parsed)
	}

	convTok, err := svc.SignConversation(10001, 20001, "mcp_conversation", 30001, 40001, 40002, 600)
	if err != nil {
		t.Fatalf("sign conversation: %v", err)
	}
	convClaims, err := svc.ParseConversation(convTok)
	if err != nil || convClaims.AgentVersionID != 40002 {
		t.Fatalf("parse conversation failed: %+v err=%v", convClaims, err)
	}

	// Security regression (C1): purpose-scoped, dispatch-scoped, and conversation-scoped tokens MUST NEVER pass Parse()!
	cliPurposeTok, err := svc.SignUserPurpose(10001, "workitem-cli-download", 1800)
	if err != nil {
		t.Fatalf("sign user purpose: %v", err)
	}
	if _, err := svc.Parse(cliPurposeTok); err == nil {
		t.Fatalf("expected Parse() to reject SignUserPurpose CLI token")
	}
	scopedTok, err := svc.SignScoped(10001, 20001, "dispatch-mcp", 88, 3600)
	if err != nil {
		t.Fatalf("sign scoped: %v", err)
	}
	if _, err := svc.Parse(scopedTok); err == nil {
		t.Fatalf("expected Parse() to reject SignScoped dispatch token")
	}
	if _, err := svc.Parse(convTok); err == nil {
		t.Fatalf("expected Parse() to reject SignConversation token")
	}
	turnTok, err := svc.SignConversationTurn(10001, 20001, "conversation-turn-mcp", ExecutionScope{
		ConversationID:  30001,
		TurnID:          1,
		DispatchAttempt: 1,
		ExecutorID:      9,
		AgentID:         40001,
		AgentVersionID:  40002,
	}, nil, 600)
	if err != nil {
		t.Fatalf("sign conversation turn: %v", err)
	}
	if _, err := svc.Parse(turnTok); err == nil {
		t.Fatalf("expected Parse() to reject SignConversationTurn token")
	}
}
