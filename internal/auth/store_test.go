package auth

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// Unknown usernames must cost as much as real ones, or the login response
// time reveals which usernames exist (red-team finding).
func TestDummyHashMatchesRealCost(t *testing.T) {
	cost, err := bcrypt.Cost(dummyHash())
	if err != nil {
		t.Fatal(err)
	}
	if cost != bcrypt.DefaultCost {
		t.Errorf("dummy hash cost = %d, want %d (the cost passwords are hashed with)", cost, bcrypt.DefaultCost)
	}
}
