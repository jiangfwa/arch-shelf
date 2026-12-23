package token

import (
	"errors"
	"regexp"
)

var (
	reUserName    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	reservedNames = map[string]bool{
		"api": true, "oauth2": true, "healthz": true, "static": true,
	}
)

func validateUserName(user string) error {
	if !reUserName.MatchString(user) {
		return errors.New("invalid user name")
	}
	if reservedNames[user] {
		return errors.New("reserved user name")
	}
	return nil
}
