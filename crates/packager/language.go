package packager

import (
	"fmt"
	"regexp"
	"strings"
)

var languagePattern = regexp.MustCompile(`^[a-z]{2}(-[A-Z]{2})?$`)

// Language is an episode language the master playlist can name.
func Language(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !languagePattern.MatchString(value) {
		return "", fmt.Errorf("language %q must use a code such as en or en-US", value)
	}
	return value, nil
}
