package remote

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// ErrGHNotLoggedIn is returned when the Mac's gh cannot tell whose GitHub account it uses.
var ErrGHNotLoggedIn = errors.New("Log in to GitHub with gh first (run gh auth login), or add the GitHub accounts allowed to connect")

// GHLogin asks the gh command (bin) which GitHub account this Mac is logged in to. gh's own
// output is not returned: it could quote a token.
func GHLogin(ctx context.Context, bin string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "api", "user", "--jq", ".login")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", ErrGHNotLoggedIn
	}
	login := strings.TrimSpace(out.String())
	if login == "" || strings.ContainsAny(login, " \n\t") {
		return "", ErrGHNotLoggedIn
	}
	return login, nil
}
