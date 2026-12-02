package auth

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The only two roles. A manager can do everything except see the financial
// totals (income/profit) and touch admins.
const (
	RoleAdmin   = "admin"
	RoleManager = "manager"
)

var (
	ErrAdminOnly      = errors.New("only an admin can manage admins")
	ErrOwnRole        = errors.New("you cannot change your own role")
	ErrInvalidRole    = errors.New("role does not exist")
	ErrUserNotFound   = errors.New("user not found")
	ErrInvalidUserID  = errors.New("invalid user id")
	ErrUserNotDeleted = errors.New("this user is not deleted")
)

// Actor is the logged-in user making the request.
type Actor struct {
	UserID string
	Role   string
}

func actorFromContext(ctx context.Context) Actor {
	userID, _ := GetUserIDFromContext(ctx)
	role, _ := GetRoleFromContext(ctx)
	return Actor{UserID: userID, Role: role}
}

// canManage checks whether the actor may give out the given role, or edit,
// delete or reset the password of a user who has it. Without this check a
// manager could create an admin or take over an admin's account.
func (a Actor) canManage(role string) error {
	if a.Role == RoleAdmin || (a.Role == RoleManager && role == RoleManager) {
		return nil
	}
	return ErrAdminOnly
}

// checkRoleID checks that the role exists and the actor may assign it.
func (as *AuthService) checkRoleID(ctx context.Context, actor Actor, roleID int32) error {
	roles, err := as.queries.GetRoles(ctx)
	if err != nil {
		return err
	}
	for _, role := range roles {
		if role.ID == roleID {
			return actor.canManage(role.Name)
		}
	}
	return ErrInvalidRole
}

// checkTarget checks that the user exists and the actor may manage them.
func (as *AuthService) checkTarget(ctx context.Context, actor Actor, userID string) (uuid.UUID, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return uuid.Nil, ErrInvalidUserID
	}
	role, err := as.queries.GetMyRole(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrUserNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	return id, actor.canManage(role.Name)
}
