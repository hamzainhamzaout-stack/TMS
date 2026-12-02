package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Robotech-Org/driver-management/internal/data/dm_svc_db"
	"github.com/Robotech-Org/driver-management/internal/domain"
	"github.com/Robotech-Org/driver-management/utils/responses"
	validator "github.com/Robotech-Org/driver-management/utils/validators"
	"github.com/go-chi/chi/v5"
)

type AuthHandler struct {
	logger  *slog.Logger
	service AuthService
}

func NewAuthHandler(logger *slog.Logger, service AuthService) *AuthHandler {
	return &AuthHandler{
		logger:  logger,
		service: service,
	}
}

// userErrorStatus picks the HTTP status for errors from the user endpoints.
func userErrorStatus(err error) int {
	switch {
	case errors.Is(err, ErrAdminOnly), errors.Is(err, ErrOwnRole):
		return http.StatusForbidden
	case errors.Is(err, ErrInvalidRole), errors.Is(err, ErrInvalidUserID):
		return http.StatusBadRequest
	case errors.Is(err, ErrUserNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrUserNotDeleted):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

func (ah *AuthHandler) CreateUserHandler(w http.ResponseWriter, r *http.Request) {
	ah.logger.Info("CreateUserHandler handler started")
	var userProfileData domain.UserCreate
	if err := json.NewDecoder(r.Body).Decode(&userProfileData); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	user, err := ah.service.CreateUser(r.Context(), actorFromContext(r.Context()), userProfileData)
	if err != nil {
		if err.Error() == fmt.Sprintf("user with email '%s' already exists", userProfileData.PhoneNumber) {
			responses.ErrorJSONResponse(err, http.StatusConflict, w, nil)
			return
		}
		responses.ErrorJSONResponse(err, userErrorStatus(err), w, nil)
		return
	}

	userResponse := domain.User{
		FirstName:   user.FirstName,
		LastName:    user.LastName,
		PhoneNumber: user.PhoneNumber,
		RoleID:      user.RoleID,
		UserName:    user.UserName,
	}

	responses.SuccessJSONResponse("success", userResponse, http.StatusOK, w)
}

func (ah *AuthHandler) UpdateUserHandler(w http.ResponseWriter, r *http.Request) {
	ah.logger.Info("UpdateUserHandler handler started")
	var userProfileData domain.UserUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&userProfileData); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	userID := chi.URLParam(r, "id")
	user, err := ah.service.UpdateUserService(r.Context(), actorFromContext(r.Context()), userID, userProfileData)
	if err != nil {
		if err.Error() == fmt.Sprintf("user with email '%s' already exists", userProfileData.PhoneNumber) {
			responses.ErrorJSONResponse(err, http.StatusConflict, w, nil)
			return
		}
		responses.ErrorJSONResponse(err, userErrorStatus(err), w, nil)
		return
	}

	userResponse := domain.User{
		FirstName:   user.FirstName,
		LastName:    user.LastName,
		PhoneNumber: user.PhoneNumber,
		RoleID:      user.RoleID,
	}

	responses.SuccessJSONResponse("success", userResponse, http.StatusOK, w)
}

func (ah *AuthHandler) DeleteUserHandler(w http.ResponseWriter, r *http.Request) {
	ah.logger.Info("DeleteUserHandler handler started")
	userID := chi.URLParam(r, "id")
	err := ah.service.DeleteUserService(r.Context(), actorFromContext(r.Context()), userID)
	if err != nil {
		responses.ErrorJSONResponse(err, userErrorStatus(err), w, nil)
		return
	}

	responses.SuccessJSONResponse("success", nil, http.StatusOK, w)
}

func (ah *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	ah.logger.Info("Login handler started")
	if r.TLS != nil {
		ah.logger.Info("request is tls")
	}
	clientType := r.Header.Get("X-Client-Type")
	if clientType == "" {
		clientType = "web"
	}
	var userLoginData domain.UserLogin
	if err := json.NewDecoder(r.Body).Decode(&userLoginData); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	if err := validator.Validate(&userLoginData); err != nil {
		errorMsg := fmt.Errorf("validation error occurred")
		responses.ErrorJSONResponse(errorMsg, http.StatusBadRequest, w, nil)
		return
	}

	accessToken, refreshToken, passwordResetToken, err := ah.performLogin(r.Context(), userLoginData)
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			ah.logger.Info("Login rejected", "user_name", userLoginData.UserName)
			responses.ErrorJSONResponse(ErrInvalidCredentials, http.StatusUnauthorized, w, nil)
			return
		}
		if errors.Is(err, ErrUserNotActive) {
			responses.ErrorJSONResponse(err, http.StatusForbidden, w, nil)
			return
		}
		ah.logger.Error("Login failed", "error", err)
		responses.ErrorJSONResponse(errors.New("login failed, please try again"), http.StatusInternalServerError, w, nil)
		return
	}

	switch clientType {
	case "mobile":
		var responseData map[string]string
		if passwordResetToken != "" {
			responseData = map[string]string{
				"reset_token": passwordResetToken,
			}
		} else {
			responseData = map[string]string{
				"access_token":  accessToken,
				"refresh_token": refreshToken,
			}
		}

		responses.SuccessJSONResponse("Successfully authenticated", responseData, http.StatusOK, w)
	case "web":
		if passwordResetToken != "" {
			setAuthCookie(w, r, "passwordResetToken", passwordResetToken, 15*time.Minute)
			responses.SuccessJSONResponse("Successfully authenticated", map[string]string{
				"reset_token": passwordResetToken,
			}, http.StatusOK, w)
		} else {
			setAuthCookie(w, r, "accessToken", accessToken, 15*time.Minute)
			setAuthCookie(w, r, "refreshToken", refreshToken, 3*time.Hour)
			responses.SuccessJSONResponse("Successfully authenticated", nil, http.StatusOK, w)
		}

	default:
		responses.ErrorJSONResponse(errors.New("unsupported client type"), http.StatusBadRequest, w, nil)
		return
	}
}

func (ah *AuthHandler) performLogin(ctx context.Context, userLoginData domain.UserLogin) (string, string, string, error) {
	return ah.service.Login(ctx, userLoginData.UserName, userLoginData.Password)
}

func (ah *AuthHandler) RefreshTokenHandler(w http.ResponseWriter, r *http.Request) {
	ah.logger.Info("Starting Refresh Token")
	refreshCookie, err := r.Cookie("refreshToken")
	if err != nil {
		if err == http.ErrNoCookie {
			ah.logger.Error("Refresh token cookie not found", "error", err)
			responses.ErrorJSONResponse(errors.New("expired"), http.StatusUnauthorized, w, nil)
		} else {
			ah.logger.Error("Failed to get refresh token cookie", "error", err)
			responses.ErrorJSONResponse(fmt.Errorf("error: %v", err), http.StatusInternalServerError, w, nil)
		}
		return
	}
	refreshToken := refreshCookie.Value
	if refreshToken == "" {
		ah.logger.Error("Refresh token is empty", "error", fmt.Errorf("refresh token is empty"))
		responses.ErrorJSONResponse(fmt.Errorf("error: %v", err), http.StatusUnauthorized, w, nil)
		return
	}

	newToken, newRefreshToken, err := ah.service.RefreshTokenService(r.Context(), refreshToken)
	if err != nil {
		ah.logger.Error("Failed to refresh token", "error", err)
		responses.ErrorJSONResponse(fmt.Errorf("failed to refresh token, please log in again"), http.StatusUnauthorized, w, nil)
		return
	}

	setAuthCookie(w, r, "accessToken", newToken, 15*time.Minute)
	setAuthCookie(w, r, "refreshToken", newRefreshToken, 3*time.Hour)

	responses.SuccessJSONResponse("Token refreshed successfully", map[string]string{
		"access_token": newToken,
	}, http.StatusOK, w)
}

func (ah *AuthHandler) ResetPasswordHandler(w http.ResponseWriter, r *http.Request) {
	ah.logger.Info("Reset Password Handler Initiated")

	resetToken, err := r.Cookie("passwordResetToken")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	var reqBody struct {
		Password string `json:"password"`
	}

	if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	if err := ah.service.ResetPasswordService(r.Context(), resetToken.Value, reqBody.Password); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, ErrUserNotActive) {
			status = http.StatusForbidden
		}
		responses.ErrorJSONResponse(err, status, w, nil)
		return
	}

	clearAuthCookie(w, r, "passwordResetToken")

	responses.SuccessJSONResponse("password reset successful", nil, http.StatusOK, w)
}

func (ah *AuthHandler) ChangePasswordHandler(w http.ResponseWriter, r *http.Request) {
	ah.logger.Info("Change Password Handler Initiated")

	userID, ok := GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("user_id not found in context"), http.StatusUnauthorized, w, nil)
		return
	}

	var req domain.ChangePasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	if err := ah.service.ChangePassword(r.Context(), userID, req); err != nil {
		switch {
		case errors.Is(err, ErrWrongCurrentPassword), errors.Is(err, ErrPasswordTooShort):
			responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		case errors.Is(err, ErrUserNotActive):
			responses.ErrorJSONResponse(err, http.StatusForbidden, w, nil)
		default:
			ah.logger.Error("Change password failed", "error", err)
			responses.ErrorJSONResponse(errors.New("failed to change password"), http.StatusInternalServerError, w, nil)
		}
		return
	}

	responses.SuccessJSONResponse("password changed successfully", nil, http.StatusOK, w)
}

func (ah *AuthHandler) AdminResetPasswordHandler(w http.ResponseWriter, r *http.Request) {
	ah.logger.Info("Admin Reset Password Handler Initiated")

	var req domain.AdminResetPasswordRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	if err := ah.service.AdminResetPassword(r.Context(), actorFromContext(r.Context()), req); err != nil {
		responses.ErrorJSONResponse(err, userErrorStatus(err), w, nil)
		return
	}

	responses.SuccessJSONResponse("user password reset successful", nil, http.StatusOK, w)
}

func (mh *AuthHandler) ProfileHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("user_id not found in context"), http.StatusUnauthorized, w, nil)
		return
	}

	mh.logger.Info("ProfileHandler handler started", "user", userID)

	userProfile, err := mh.service.GetUserProfile(r.Context(), userID)
	if err != nil {
		mh.logger.Error("failed to get user profile", "error", err)
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	responses.SuccessJSONResponse("success", userProfile, http.StatusOK, w)
}

func (ah *AuthHandler) LogoutHandler(w http.ResponseWriter, r *http.Request) {
	refreshCookie, err := r.Cookie("refreshToken")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	refreshToken := refreshCookie.Value
	if refreshToken == "" {

		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	if refreshToken == "" {
		ah.logger.Error("Empty refresh token provided")
		responses.ErrorJSONResponse(errors.New("error getting the token"), http.StatusBadRequest, w, nil)
		return
	}

	logoutMessage, err := ah.service.LogoutService(r.Context(), refreshToken)
	if err != nil {
		ah.logger.Error("Failed to logout", "error", err)
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	clearAuthCookie(w, r, "accessToken")
	clearAuthCookie(w, r, "refreshToken")

	responses.SuccessJSONResponse("Logout successful", map[string]string{
		"message": logoutMessage,
	}, http.StatusOK, w)
}

func (ah *AuthHandler) GetRolesHandler(w http.ResponseWriter, r *http.Request) {
	roles, err := ah.service.GetRolesService(r.Context())
	if err != nil {
		ah.logger.Error("Failed to get roles", "error", err)
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	responses.SuccessJSONResponse("Roles retrieved successfully", roles, http.StatusOK, w)
}

func (ah *AuthHandler) CreateRoleHandler(w http.ResponseWriter, r *http.Request) {
	var role domain.Role
	if err := json.NewDecoder(r.Body).Decode(&role); err != nil {
		ah.logger.Error("Failed to decode role", "error", err)
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	createdRole, err := ah.service.CreateRoleService(r.Context(), role)
	if err != nil {
		ah.logger.Error("Failed to create role", "error", err)
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	responses.SuccessJSONResponse("Role created successfully", createdRole, http.StatusCreated, w)
}

func (ah *AuthHandler) UpdateRoleHandler(w http.ResponseWriter, r *http.Request) {
	var role domain.Role
	if err := json.NewDecoder(r.Body).Decode(&role); err != nil {
		ah.logger.Error("Failed to decode role", "error", err)
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	updatedRole, err := ah.service.UpdateRoleService(r.Context(), role)
	if err != nil {
		ah.logger.Error("Failed to update role", "error", err)
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	responses.SuccessJSONResponse("Role updated successfully", updatedRole, http.StatusOK, w)
}

func (ah *AuthHandler) DeleteRoleHandler(w http.ResponseWriter, r *http.Request) {
	roleID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		ah.logger.Error("Failed to parse role ID", "error", err)
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	err = ah.service.DeleteRoleService(r.Context(), int32(roleID))
	if err != nil {
		ah.logger.Error("Failed to delete role", "error", err)
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	responses.SuccessJSONResponse("Role deleted successfully", nil, http.StatusOK, w)
}

// userResponse is a user as sent to clients: DB-only fields (password_hash) never leave.
type userResponse struct {
	ID          string    `json:"id"`
	UserName    string    `json:"user_name"`
	FirstName   string    `json:"first_name"`
	LastName    string    `json:"last_name"`
	PhoneNumber string    `json:"phone_number"`
	RoleID      int32     `json:"role_id"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func toUserResponse(u dm_svc_db.User) userResponse {
	return userResponse{
		ID:          u.ID.String(),
		UserName:    u.UserName,
		FirstName:   u.FirstName,
		LastName:    u.LastName,
		PhoneNumber: u.PhoneNumber,
		RoleID:      u.RoleID,
		Status:      string(u.Status),
		CreatedAt:   u.CreatedAt,
		UpdatedAt:   u.UpdatedAt,
	}
}

// GetUsersHandler lists users. With ?deleted=true it lists only deleted users.
func (ah *AuthHandler) GetUsersHandler(w http.ResponseWriter, r *http.Request) {
	deleted := false
	if value := r.URL.Query().Get("deleted"); value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			responses.ErrorJSONResponse(errors.New("deleted must be true or false"), http.StatusBadRequest, w, nil)
			return
		}
		deleted = parsed
	}
	var users []dm_svc_db.User
	var err error
	if deleted {
		users, err = ah.service.GetDeletedUsersService(r.Context())
	} else {
		users, err = ah.service.GetUsersService(r.Context())
	}
	if err != nil {
		ah.logger.Error("Failed to get users", "error", err)
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	out := make([]userResponse, 0, len(users))
	for _, u := range users {
		out = append(out, toUserResponse(u))
	}

	responses.SuccessJSONResponse("Users retrieved successfully", out, http.StatusOK, w)
}

// RestoreUserHandler undoes a soft delete: POST /admin/user/{id}/restore.
func (ah *AuthHandler) RestoreUserHandler(w http.ResponseWriter, r *http.Request) {
	user, err := ah.service.RestoreUserService(r.Context(), actorFromContext(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, userErrorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("user restored", toUserResponse(user), http.StatusOK, w)
}

func (ah *AuthHandler) UpdateProfileHandler(w http.ResponseWriter, r *http.Request) {
	ah.logger.Info("UpdateProfileHandler handler started")

	userID, ok := GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("user_id not found in context"), http.StatusUnauthorized, w, nil)
		return
	}

	var req domain.UpdateUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	user, err := ah.service.UpdateUserProfile(r.Context(), userID, req)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	data := map[string]interface{}{
		"message":      "Profile updated successfully",
		"first_name":   user.FirstName,
		"last_name":    user.LastName,
		"status":       user.Status,
		"phone_number": user.PhoneNumber,
	}

	responses.SuccessJSONResponse("success", data, http.StatusOK, w)
}
