package httpx

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/registry"
	"github.com/Hello-Word-JAVA/squadforge/server-go/internal/platform/result"
)

func ReadJSON(r *http.Request, dst any) *result.BizError {
	if r.Body == nil {
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 16*1024*1024))
	if err != nil || len(strings.TrimSpace(string(body))) == 0 {
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	return nil
}

func ReadOptionalJSON(r *http.Request, dst any) *result.BizError {
	if r.Body == nil {
		return nil
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 16*1024*1024))
	if err != nil {
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	return nil
}

func PathInt64(r *http.Request, name string) (int64, *result.BizError) {
	raw := strings.TrimSpace(registry.PathParam(r, name))
	val, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, result.FromErrorDef(result.ErrParamInvalid, http.StatusOK)
	}
	return val, nil
}

func QueryInt(r *http.Request, name string, def int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

func QueryInt64Ptr(r *http.Request, name string) *int64 {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil
	}
	return &v
}

func PageParams(r *http.Request) (pageNum, pageSize, offset int) {
	pageNum = QueryInt(r, "pageNum", QueryInt(r, "page", 1))
	if pageNum < 1 {
		pageNum = 1
	}
	pageSize = QueryInt(r, "pageSize", QueryInt(r, "size", 20))
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}
	offset = (pageNum - 1) * pageSize
	return pageNum, pageSize, offset
}
