package api

import (
	"errors"
	"net/http"

	"github.com/ranfish/pt-forward/internal/auth"
	"github.com/ranfish/pt-forward/internal/middleware"
	"github.com/ranfish/pt-forward/internal/model"
)

type AuthHandler struct {
	authManager *auth.AuthManager
}

func NewAuthHandler(authManager *auth.AuthManager) *AuthHandler {
	return &AuthHandler{authManager: authManager}
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h *AuthHandler) HandleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}

	var req loginRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.Username == "" || req.Password == "" {
		Error(w, http.StatusBadRequest, 40001, "用户名和密码不能为空")
		return
	}

	clientIP := extractIP(r)
	pair, err := h.authManager.Login(r.Context(), req.Username, req.Password, clientIP)
	if err != nil {
		writeAppError(w, err)
		return
	}

	auditLog(r, "auth", "login", "user", req.Username, "", "success")
	Success(w, pair)
}

type refreshRequest struct {
	RefreshToken string `json:"refreshToken"`
}

func (h *AuthHandler) HandleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}

	var req refreshRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.RefreshToken == "" {
		Error(w, http.StatusBadRequest, 40001, "refreshToken 不能为空")
		return
	}

	pair, err := h.authManager.RefreshTokens(req.RefreshToken)
	if err != nil {
		writeAppError(w, err)
		return
	}

	Success(w, pair)
}

func (h *AuthHandler) HandleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}

	initialized := h.authManager.IsInitialized(r.Context())
	resp := struct {
		Initialized bool   `json:"initialized"`
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
	}{
		Initialized: initialized,
	}

	if initialized {
		user, err := h.authManager.GetUserInfo(r.Context())
		if err == nil {
			resp.Username = user.Username
			resp.DisplayName = user.DisplayName
		}
	}

	Success(w, resp)
}

func (h *AuthHandler) HandleSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSONBody(w, r, &req) {
		return
	}

	if err := h.authManager.SetupAdmin(r.Context(), req.Username, req.Password); err != nil {
		writeAppError(w, err)
		return
	}

	Success(w, map[string]interface{}{"initialized": true})
}

type changePasswordRequest struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

func (h *AuthHandler) HandlePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		methodNotAllowed(w)
		return
	}

	var req changePasswordRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.OldPassword == "" || req.NewPassword == "" {
		Error(w, http.StatusBadRequest, 40001, "旧密码和新密码不能为空")
		return
	}

	if err := h.authManager.VerifyPassword(r.Context(), req.OldPassword); err != nil {
		writeAppError(w, err)
		return
	}

	if err := h.authManager.SetPassword(r.Context(), req.NewPassword); err != nil {
		writeAppError(w, err)
		return
	}

	// §59.645 V-1: 换锁——旧 access+refresh token 全部立即失效（单管理
	// 员模型「改密=全世界重新登录」；ops token 独立通道不受影响）。降级
	// 保底：换锁失败（settings 持久化异常）回落 RevokeAllRefreshTokens
	// （refresh 仍吊销·access 剩余有效期内可用——旧语义）+响应如实披露。
	if rotErr := h.authManager.RotateSigningKey(r.Context()); rotErr != nil {
		h.authManager.RevokeAllRefreshTokens()
		Error(w, http.StatusInternalServerError, 50000, "密码已更新，refresh token 已吊销；但会话吊销不完整（access token 剩余有效期内仍可用，最长 30 分钟）")
		return
	}
	Success(w, nil)
}

type updateProfileRequest struct {
	DisplayName string `json:"displayName"`
}

func (h *AuthHandler) HandleProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		user, err := h.authManager.GetUserInfo(r.Context())
		if err != nil {
			writeAppError(w, err)
			return
		}
		Success(w, map[string]interface{}{
			"username":    user.Username,
			"displayName": user.DisplayName,
		})
		return
	}

	if r.Method != http.MethodPut {
		methodNotAllowed(w)
		return
	}

	var req updateProfileRequest
	if !decodeJSONBody(w, r, &req) {
		return
	}
	if req.DisplayName == "" {
		Error(w, http.StatusBadRequest, 40001, "显示名不能为空")
		return
	}

	if err := h.authManager.UpdateProfile(r.Context(), req.DisplayName); err != nil {
		writeAppError(w, err)
		return
	}

	Success(w, nil)
}

func extractIP(r *http.Request) string {
	return middleware.ExtractIP(r)
}

func writeAppError(w http.ResponseWriter, err error) {
	var appErr *model.AppError
	if errors.As(err, &appErr) {
		httpStatus := mapCodeToHTTP(appErr.Code)
		Error(w, httpStatus, appErr.Code, appErr.Message)
		return
	}
	Error(w, http.StatusInternalServerError, 50000, "内部错误")
}

func mapCodeToHTTP(code int) int {
	switch {
	case code >= 40001 && code <= 40099:
		return http.StatusBadRequest
	case code >= 40100 && code <= 40199:
		return http.StatusUnauthorized
	case code == 40900:
		return http.StatusConflict
	case code == 42901:
		return http.StatusTooManyRequests
	case code >= 40400 && code <= 40499:
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}
