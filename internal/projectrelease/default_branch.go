package projectrelease

import (
	"context"
	"errors"
	"os"
	"strings"
)

// RemoteDefaultBranch resolves HEAD before accepting an Argo source that uses
// the symbolic default branch instead of an explicit deployment branch.
func RemoteDefaultBranch(ctx context.Context, remote string) (string, error) {
	if remote == "" || strings.HasPrefix(remote, "-") {
		return "", errors.New("invalid release repository")
	}
	dir, err := os.MkdirTemp("", "suparship-ref-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	out, err := (repo{ctx, dir}).git(nil, "ls-remote", "--symref", remote, "HEAD")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		ref, ok := strings.CutPrefix(line, "ref: refs/heads/")
		if !ok {
			continue
		}
		branch, target, ok := strings.Cut(ref, "\t")
		if ok && target == "HEAD" && branch != "" {
			return branch, nil
		}
	}
	return "", errors.New("release repository HEAD does not identify a branch")
}
