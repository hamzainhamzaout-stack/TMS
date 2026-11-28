package auth

import "testing"

func TestCanManage(t *testing.T) {
	tests := []struct {
		actor, target string
		allowed       bool
	}{
		{RoleAdmin, RoleAdmin, true},
		{RoleAdmin, RoleManager, true},
		{RoleManager, RoleManager, true},
		{RoleManager, RoleAdmin, false},
		{"fleet_manager", RoleManager, false},
		{"", RoleManager, false},
	}
	for _, tc := range tests {
		err := Actor{Role: tc.actor}.canManage(tc.target)
		if (err == nil) != tc.allowed {
			t.Errorf("%q managing %q: err = %v, want allowed = %v", tc.actor, tc.target, err, tc.allowed)
		}
	}
}
