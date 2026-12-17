package authctx

import (
	"context"
	"net/http"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/i18n"
)

type Principal struct {
	UserID             int64
	Username           string
	IsAdmin            bool
	CurrentWorkspaceID int64
	WorkspaceRole      string
	Locale             i18n.Locale
	JTI                string
	RawToken           string
	RestrictedEmail    bool
}

type ctxKey struct{}

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

func FromContext(ctx context.Context) *Principal {
	if p, ok := ctx.Value(ctxKey{}).(*Principal); ok {
		return p
	}
	return nil
}

func FromRequest(r *http.Request) *Principal {
	if r == nil {
		return nil
	}
	return FromContext(r.Context())
}

func LocaleFromRequest(r *http.Request) i18n.Locale {
	if p := FromRequest(r); p != nil && p.Locale != "" {
		return p.Locale
	}
	if r == nil {
		return i18n.LocaleZhCN
	}
	return i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language"))
}
