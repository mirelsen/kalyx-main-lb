package buildinfo

import (
	"os/exec"
	"strings"
	"sync"
	"time"
)

var (
	runningCommitOnce sync.Once
	runningCommit     string
)

// CaptureRunningCommit remembers the commit that was checked out when this process started.
// A later git pull must not change the version shown for the process that is still running.
func CaptureRunningCommit() string {
	runningCommitOnce.Do(func() {
		runningCommit = GitHead("/app")
		if runningCommit == "" {
			runningCommit = GitHead("/root/kalyx")
		}
		if runningCommit == "" {
			runningCommit = GitHead(".")
		}
		if runningCommit == "" {
			runningCommit = CodeVersion()
		}
	})
	return runningCommit
}

func RunningCommit() string {
	if v := CaptureRunningCommit(); v != "" {
		return v
	}
	return CodeVersion()
}

func GitHead(dir string) string {
	return gitHead(dir)
}

func GitOutput(dir string, args ...string) (string, error) {
	dir = strings.TrimSpace(dir)
	cmdArgs := []string{"-c", "safe.directory=*"}
	if dir != "" {
		cmdArgs = append(cmdArgs, "-C", dir)
	}
	cmdArgs = append(cmdArgs, args...)
	cmd := exec.Command("git", cmdArgs...)
	cmd.Env = append(cmd.Environ(), "TZ=Europe/Bucharest")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// DateVersion turns a commit into 221226, or 221226.1 when that day already has an earlier commit.
func DateVersion(repo, commit string) string {
	commit = normalizeVersion(commit)
	repo = strings.TrimSpace(repo)
	if commit == "" || repo == "" {
		return ""
	}
	full, err := GitOutput(repo, "rev-parse", commit)
	if err != nil || full == "" {
		return ""
	}
	day, err := GitOutput(repo, "show", "-s", "--date=format-local:%d%m%y", "--format=%cd", full)
	if err != nil || day == "" {
		return ""
	}
	list, err := GitOutput(repo, "rev-list", "--first-parent", "--reverse", full)
	if err != nil || list == "" {
		return day
	}
	index := 0
	for _, item := range strings.Split(list, "\n") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		itemDay, dayErr := GitOutput(repo, "show", "-s", "--date=format-local:%d%m%y", "--format=%cd", item)
		if dayErr != nil || itemDay != day {
			continue
		}
		index++
		if item == full {
			if index <= 1 {
				return day
			}
			return day + "." + itoa(index-1)
		}
	}
	return day
}

func itoa(n int) string {
	if n <= 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func BucharestDay(t time.Time) string {
	loc, err := time.LoadLocation("Europe/Bucharest")
	if err != nil {
		loc = time.FixedZone("EET", 2*3600)
	}
	return t.In(loc).Format("020106")
}
