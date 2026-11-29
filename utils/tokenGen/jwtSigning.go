package tokenGen

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/Robotech-Org/driver-management/internal/data/dm_svc_db"
	"github.com/golang-jwt/jwt/v4"
	"github.com/google/uuid"
)

type Claims struct {
	UserID   string              `json:"user_id"`
	Status   dm_svc_db.UserState `json:"user_state"`
	RoleName string              `json:"role,omitempty"`
	// TokenVersion is only set on refresh tokens.
	TokenVersion int32 `json:"ver,omitempty"`
	jwt.RegisteredClaims
}

// Generate Access And Refresh Tokens For Users in the Authentication Flow
func GenerateTokens(user *dm_svc_db.User, role dm_svc_db.Role) (string, string, error) {
	secretKey := os.Getenv("SECRET_KEY")
	if secretKey == "" {
		return "", "", errors.New("no secret key")
	}

	iat := time.Now()

	// Generate Access Token (15 minutes expiry)
	accessClaims := &Claims{
		UserID:   user.ID.String(),
		Status:   user.Status,
		RoleName: role.Name,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(iat),
			NotBefore: jwt.NewNumericDate(iat),
			ExpiresAt: jwt.NewNumericDate(iat.Add(15 * time.Minute)),
			Issuer:    "FMS-Users",
		},
	}

	accessToken := jwt.NewWithClaims(jwt.SigningMethodHS256, accessClaims)
	accessTokenString, err := accessToken.SignedString([]byte(secretKey))
	if err != nil {
		return "", "", err
	}

	// Generate Refresh Token (24 hours expiry)
	refreshClaims := &Claims{
		UserID:       user.ID.String(),
		TokenVersion: user.TokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(iat),
			NotBefore: jwt.NewNumericDate(iat),
			ExpiresAt: jwt.NewNumericDate(iat.Add(24 * time.Hour)),
			Issuer:    "FMS-Users",
		},
	}

	refreshToken := jwt.NewWithClaims(jwt.SigningMethodHS256, refreshClaims)
	refreshTokenString, err := refreshToken.SignedString([]byte(secretKey))
	if err != nil {
		return "", "", err
	}

	return accessTokenString, refreshTokenString, nil
}

// Parse Token and Retrieve Token Claims
func ParseToken(tokenString string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(os.Getenv("SECRET_KEY")), nil
	})

	if err != nil || !token.Valid {
		return nil, err
	}

	return token.Claims.(*Claims), nil
}

func GenerateNewAccessToken(refreshToken string, queries *dm_svc_db.Queries, ctx context.Context) (string, string, error) {
	token, err := jwt.ParseWithClaims(refreshToken, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(os.Getenv("SECRET_KEY")), nil
	})
	if err != nil || !token.Valid {
		return "", "", err
	}
	claims, ok := token.Claims.(*Claims)

	if !ok || claims.ExpiresAt.Unix() < time.Now().Unix() {
		return "", "", fmt.Errorf("refresh token has expired")
	}

	iat := time.Now()

	userID, err := uuid.Parse(claims.UserID)
	if err != nil {
		return "", "", err
	}
	user, err := queries.GetUserByID(ctx, userID)
	if err != nil {
		return "", "", err
	}
	// Deleted, deactivated and not-yet-set-up users can't stay logged in.
	if user.Status != dm_svc_db.UserStateActive {
		return "", "", errors.New("account is not active")
	}
	// The version goes up when the password is reset by email, which makes
	// every older refresh token useless.
	if claims.TokenVersion != user.TokenVersion {
		return "", "", errors.New("refresh token was revoked")
	}
	role, err := queries.GetMyRole(ctx, userID)
	if err != nil {
		return "", "", err
	}

	newAccessClaims := &Claims{
		UserID:   claims.UserID,
		Status:   claims.Status,
		RoleName: role.Name,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(iat),
			NotBefore: jwt.NewNumericDate(iat),
			ExpiresAt: jwt.NewNumericDate(iat.Add(15 * time.Minute)),
			Issuer:    "FMS-Users",
		},
	}
	newAccessToken := jwt.NewWithClaims(jwt.SigningMethodHS256, newAccessClaims)
	newAccessTokenString, err := newAccessToken.SignedString([]byte(os.Getenv("SECRET_KEY")))
	if err != nil {
		return "", "", err
	}

	newRefreshClaims := &Claims{
		UserID:       claims.UserID,
		TokenVersion: user.TokenVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(iat),
			NotBefore: jwt.NewNumericDate(iat),
			ExpiresAt: jwt.NewNumericDate(iat.Add(24 * time.Hour)),
			Issuer:    "FMS-Users",
		},
	}
	newRefreshToken := jwt.NewWithClaims(jwt.SigningMethodHS256, newRefreshClaims)
	newRefreshTokenString, err := newRefreshToken.SignedString([]byte(os.Getenv("SECRET_KEY")))
	if err != nil {
		return "", "", err
	}
	return newAccessTokenString, newRefreshTokenString, nil
}

func ValidateRefreshToken(refreshToken string, context context.Context) (int, error) {
	if refreshToken == "" {
		return http.StatusBadRequest, fmt.Errorf("refresh token is empty")
	}

	claims := &Claims{}
	token, err := jwt.ParseWithClaims(refreshToken, claims, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(os.Getenv("SECRET_KEY")), nil
	})

	if err != nil || !token.Valid {
		return http.StatusBadRequest, fmt.Errorf("invalid refresh token")
	}

	if claims.ExpiresAt.Unix() < time.Now().Unix() {
		return http.StatusBadRequest, fmt.Errorf("refresh token has expired")
	}

	return http.StatusOK, nil
}

const passwordResetIssuer = "FMS-Users-PasswordReset"

type PasswordResetClaims struct {
	UserID string `json:"user_id"`
	jwt.RegisteredClaims
}

func GeneratePasswordResetToken(userID string) (string, error) {
	secretKey := os.Getenv("SECRET_KEY")
	if secretKey == "" {
		return "", errors.New("no secret key")
	}

	iat := time.Now()

	claims := &PasswordResetClaims{
		UserID: userID,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(iat),
			NotBefore: jwt.NewNumericDate(iat),
			ExpiresAt: jwt.NewNumericDate(iat.Add(15 * time.Minute)), // Short-lived token
			Issuer:    passwordResetIssuer,
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString([]byte(secretKey))
	if err != nil {
		return "", err
	}
	return tokenString, nil
}

func ValidatePasswordResetToken(tokenString string) (string, error) {
	claims := &PasswordResetClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}
		return []byte(os.Getenv("SECRET_KEY")), nil
	})

	// Login tokens are signed with the same key, so the issuer must be checked too.
	if err != nil || !token.Valid || claims.Issuer != passwordResetIssuer {
		return "", fmt.Errorf("invalid password reset token")
	}

	if claims.ExpiresAt.Unix() < time.Now().Unix() {
		return "", fmt.Errorf("password reset token has expired")
	}

	return claims.UserID, nil
}
