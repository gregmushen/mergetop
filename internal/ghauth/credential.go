package ghauth

import (
	"os/exec"
	"strings"
)

func Credential() (string, error) {
	output, err := exec.Command("gh", "auth", "token", "--hostname", "github.com").Output()
	return strings.TrimSpace(string(output)), err
}
