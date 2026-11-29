package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/Robotech-Org/driver-management/internal/domain"
	"github.com/Robotech-Org/driver-management/utils/responses"
)

// decodeSmallJSON limits the body to 16 KB, because some of these endpoints are public.
func decodeSmallJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		responses.ErrorJSONResponse(errors.New("invalid request body"), http.StatusBadRequest, w, nil)
		return false
	}
	return true
}

func (ah *AuthHandler) resetError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrInvalidEmail), errors.Is(err, ErrInvalidResetLink), errors.Is(err, ErrInvalidCode),
		errors.Is(err, ErrPasswordTooShort), errors.Is(err, ErrPasswordTooLong), errors.Is(err, ErrWrongCurrentPassword):
		status = http.StatusBadRequest
	case errors.Is(err, ErrEmailTaken):
		status = http.StatusConflict
	case errors.Is(err, ErrTooManyRequests):
		status = http.StatusTooManyRequests
	case errors.Is(err, ErrEmailNotSent):
		status = http.StatusBadGateway
	default:
		ah.logger.Error("password reset or email change failed", "error", err)
		err = errors.New("something went wrong, please try again")
	}
	responses.ErrorJSONResponse(err, status, w, nil)
}

func (ah *AuthHandler) ForgotPasswordHandler(w http.ResponseWriter, r *http.Request) {
	var req domain.ForgotPasswordRequest
	if !decodeSmallJSON(w, r, &req) {
		return
	}

	// In the background, so the reply is the same and just as fast whether or
	// not the email exists. r.Context() is cancelled once we reply, so the
	// background work needs its own context.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := ah.service.RequestPasswordReset(ctx, req.Email); err != nil {
			ah.logger.Error("password reset request failed", "error", err)
		}
	}()

	responses.SuccessJSONResponse("If this email is registered, we sent a reset link.", nil, http.StatusOK, w)
}

func (ah *AuthHandler) ResetPasswordWithLinkHandler(w http.ResponseWriter, r *http.Request) {
	var req domain.ResetPasswordRequest
	if !decodeSmallJSON(w, r, &req) {
		return
	}
	if err := ah.service.ResetPasswordWithLink(r.Context(), req.Token, req.Password); err != nil {
		ah.resetError(w, err)
		return
	}
	clearAuthCookie(w, r, "accessToken")
	clearAuthCookie(w, r, "refreshToken")
	responses.SuccessJSONResponse("password reset successful, please log in", nil, http.StatusOK, w)
}

func (ah *AuthHandler) StartEmailChangeHandler(w http.ResponseWriter, r *http.Request) {
	var req domain.ChangeEmailRequest
	if !decodeSmallJSON(w, r, &req) {
		return
	}
	userID, _ := GetUserIDFromContext(r.Context())
	if err := ah.service.StartEmailChange(r.Context(), userID, req); err != nil {
		ah.resetError(w, err)
		return
	}
	responses.SuccessJSONResponse("we sent a code to the new email", nil, http.StatusOK, w)
}

func (ah *AuthHandler) ConfirmEmailChangeHandler(w http.ResponseWriter, r *http.Request) {
	var req domain.ConfirmEmailRequest
	if !decodeSmallJSON(w, r, &req) {
		return
	}
	userID, _ := GetUserIDFromContext(r.Context())
	if err := ah.service.ConfirmEmailChange(r.Context(), userID, req.Code); err != nil {
		ah.resetError(w, err)
		return
	}
	responses.SuccessJSONResponse("email updated", nil, http.StatusOK, w)
}
