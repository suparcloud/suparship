package gitops

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type CommitSummary struct {
	Hash    string   `json:"hash"`
	Date    string   `json:"date"`
	Author  string   `json:"author"`
	Subject string   `json:"subject"`
	Files   []string `json:"files"`
}

// RecentCommits uses a separate shallow bare clone so browsing cannot reset
// the publisher's working tree or interfere with an in-flight publish.
func (p *Publisher) RecentCommits(ctx context.Context) ([]CommitSummary, error) {
	dir, err := os.MkdirTemp("", "ship-history-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err = p.git(ctx, dir, "clone", "--bare", "--single-branch", "--no-tags", "--depth=26", "--branch="+p.cfg.Branch, "--", p.embedCredentials(p.cfg.RepoURL), "repo"); err != nil {
		return nil, fmt.Errorf("cannot read repository")
	}
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir + "/repo"
		out, err := cmd.Output()
		return string(out), err
	}
	data, err := run("log", "-25", "--format=%H%x00%cI%x00%an%x00%s")
	if err != nil {
		return nil, err
	}
	results := []CommitSummary{}
	for _, line := range strings.Split(strings.TrimSuffix(data, "\n"), "\n") {
		fields := strings.SplitN(line, "\x00", 4)
		if len(fields) != 4 {
			continue
		}
		paths, err := run("diff-tree", "--root", "--no-commit-id", "--name-only", "-r", "-z", "--diff-merges=first-parent", fields[0])
		if err != nil {
			return nil, err
		}
		files := []string{}
		if paths != "" {
			files = strings.Split(strings.TrimSuffix(paths, "\x00"), "\x00")
		}
		results = append(results, CommitSummary{fields[0], fields[1], fields[2], fields[3], files})
	}
	return results, nil
}
