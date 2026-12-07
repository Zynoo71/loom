package dreamina

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/upstream"
)

// Status is how Jimeng's CLI stands on this machine, for the admin UI.
type Status struct {
	Tool     string  `json:"tool"` // the CLI it is: dreamina, or jimeng-novel in its place
	LoggedIn bool    `json:"logged_in"`
	Credits  float64 `json:"credits"`           // total_credit, when logged in
	Login    string  `json:"login,omitempty"`   // the command that logs in, when logged out
	Error    string  `json:"error,omitempty"`   // why it could not tell: not found, timed out, other output
	Version  string  `json:"version,omitempty"` // installed, as the installer recorded it
	Latest   string  `json:"latest,omitempty"`  // a newer version, when there is one
	Notes    string  `json:"notes,omitempty"`   // its release notes
	Update   string  `json:"update,omitempty"`  // the command that updates it, when there is a newer version
}

// UpdateCommand installs or updates the CLI, as Dreamina's release notes say.
const UpdateCommand = "curl -s https://jimeng.jianying.com/cli | bash"

// latestReleaseURL is where the installer reads the latest version; it saves that file as
// ~/.dreamina_cli/version.json.
var latestReleaseURL = "https://lf3-static.bytednsdoc.com/obj/eden-cn/psj_hupthlyk/ljhwZthlaukjlkulzlp/version.json"

const (
	latestReleaseTimeout = 5 * time.Second
	versionTimeout       = 10 * time.Second
)

type release struct {
	Version string `json:"version"`
	Notes   string `json:"release_notes"`
}

func CheckStatus(ctx context.Context, command string) Status {
	presetCLI.expire()
	return pickCLI(ctx, command).status(ctx)
}

func Credits(ctx context.Context, command string) (float64, error) {
	return pickCLI(ctx, command).balance(ctx)
}

// status runs `dreamina user_credit`, which answers only when logged in (the CLI has no status command),
// and compares the installed version with the latest (the CLI does not say when it is out of date).
func (c dreaminaCLI) status(ctx context.Context) Status {
	command := string(c)
	status := Status{Tool: provider.DreaminaCommand}
	totalCredits, output, err := userCredit(ctx, command)
	switch {
	case err != nil:
		status.Error = err.Error()
	case totalCredits != nil:
		status.LoggedIn, status.Credits = true, *totalCredits
	case !asksToLogIn(output):
		status.Error = firstLine(output)
	default:
		status.Login = command + " login"
	}

	installed, ok := installedRelease()
	if !ok {
		return status
	}
	status.Version = installed.Version
	ctx, cancel := context.WithTimeout(ctx, latestReleaseTimeout)
	defer cancel()
	var latest release
	if getJSON(ctx, latestReleaseURL, &latest) == nil && isNewerVersion(latest.Version, installed.Version) {
		status.Latest, status.Notes, status.Update = latest.Version, latest.Notes, UpdateCommand
	}
	return status
}

func installedRelease() (installed release, ok bool) {
	home, _ := os.UserHomeDir()
	versionFile, err := os.ReadFile(filepath.Join(home, ".dreamina_cli", "version.json"))
	if err != nil || json.Unmarshal(versionFile, &installed) != nil {
		return release{}, false
	}
	return installed, true
}

func (c dreaminaCLI) balance(ctx context.Context) (float64, error) {
	totalCredits, output, err := userCredit(ctx, string(c))
	switch {
	case err != nil:
		return 0, err
	case totalCredits != nil:
		return *totalCredits, nil
	case asksToLogIn(output):
		return 0, fmt.Errorf("not logged in: run %s login", c)
	}
	return 0, errors.New(firstLine(output))
}

func (c dreaminaCLI) isLoggedIn(ctx context.Context) bool {
	totalCredits, _, err := userCredit(ctx, string(c))
	return err == nil && totalCredits != nil
}

// userCredit runs `dreamina user_credit`. totalCredits is nil when it answers with something else (logged out,
// say), which output then holds.
func userCredit(ctx context.Context, command string) (totalCredits *float64, output string, err error) {
	var credit struct {
		Total *float64 `json:"total_credit"`
	}
	output, err = runCommand(ctx, command, accountTimeout, "user_credit")
	if err != nil || decodeFirstJSON(output, &credit) != nil {
		return nil, output, err
	}
	return credit.Total, output, nil
}

func asksToLogIn(output string) bool {
	return strings.Contains(output, "登录") || strings.Contains(strings.ToLower(output), "login")
}

func getJSON(ctx context.Context, url string, into any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := upstream.Client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	return json.NewDecoder(response.Body).Decode(into)
}

// isNewerVersion compares dotted numbers, not text: 1.4.10 is after 1.4.9.
func isNewerVersion(candidate, installed string) bool {
	candidateParts, installedParts := strings.Split(candidate, "."), strings.Split(installed, ".")
	for i := 0; i < len(candidateParts) || i < len(installedParts); i++ {
		var candidateNumber, installedNumber int
		if i < len(candidateParts) {
			candidateNumber, _ = strconv.Atoi(candidateParts[i])
		}
		if i < len(installedParts) {
			installedNumber, _ = strconv.Atoi(installedParts[i])
		}
		if candidateNumber != installedNumber {
			return candidateNumber > installedNumber
		}
	}
	return false
}
