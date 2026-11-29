package domain

type UserLogin struct {
	UserName string `json:"user_name"`
	Password string `json:"password"`
}

type User struct {
	UserName    string `json:"user_name"`
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	PhoneNumber string `json:"phone_number"`
	// Password    string `json:"password"`
	RoleID int32 `json:"role_id"`
}

type UserCreate struct {
	UserName    string `json:"user_name"`
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	PhoneNumber string `json:"phone_number"`
	Password    string `json:"password"`
	RoleID      int32  `json:"role_id"`
}

// Fields left out of the request keep their current value.
type UserUpdateRequest struct {
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	PhoneNumber string `json:"phone_number"`
	RoleID      int32  `json:"role_id"`
}

type Role struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

type UpdateUserRequest struct {
	FirstName *string `json:"first_name"`
	LastName  *string `json:"last_name"`
}

type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type AdminResetPasswordRequest struct {
	UserID            string `json:"user_id"`
	TemporaryPassword string `json:"temporary_password"`
}

type ForgotPasswordRequest struct {
	Email string `json:"email"`
}

type ResetPasswordRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

type ChangeEmailRequest struct {
	CurrentPassword string `json:"current_password"`
	NewEmail        string `json:"new_email"`
}

type ConfirmEmailRequest struct {
	Code string `json:"code"`
}
