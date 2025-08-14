// Copyright 2023 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package appends defines an Analyzer that detects
// if there is only one variable in append.
package nellmerge

import (
	"bufio"
	"bytes"
	_ "embed"
	"fmt"
	"go/token"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
)

var Analyzer = &analysis.Analyzer{
	Name:     "nellmerge",
	Doc:      "does a thing",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	log("Called")

	// Infer repository root for the code that we're looking at.
	repoRoot, err := inferRepoRoot(pass)
	if err != nil {
		log("ERROR from inferRepoRoot: %v", err)
		return nil, err
	}

	// Get current changes w.r.t. master.
	currentPatch, err := getCurrentPatch(pass, repoRoot)
	if err != nil {
		log("ERROR from getCurrentPatch: %v", err)
		return nil, err
	}
	log("getCurrentPatch ->\n%v", currentPatch)

	// Infer target repository root.
	targetRoot, err := inferTargetRoot(pass, repoRoot)
	if err != nil {
		log("ERROR from inferTargetRoot: %v", err)
		return nil, err
	}

	// Test against the target.
	err = testPatchAgainstTarget(pass, repoRoot, targetRoot, currentPatch)
	if err != nil {
		log("ERROR from testPatchAgainstTarget: %v", err)
		return nil, err
	}

	return nil, nil
}

func testPatchAgainstTarget(pass *analysis.Pass, repoRoot, targetRoot, currentPatch string) error {
	// Check that the target is clean.
	err := checkClean(targetRoot)
	if err != nil {
		return err
	}

	// Create test branch.
	base := "origin/master"
	testBranch := "nell-merge-test-12"
	err = createTestBranch(targetRoot, base, testBranch)
	if err != nil {
		return err
	}
	defer cleanUpTestBranch(targetRoot, base, testBranch)

	// Apply patch on the test branch.
	cmd := exec.Command("git", "apply", "-3", "-")
	cmd.Dir = targetRoot
	cmd.Stdin = strings.NewReader(currentPatch)
	out, err := cmd.CombinedOutput()
	log("applying patch: err=%v out=\n%v", err, string(out))

	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "U ") {
			unmergedFilePath := strings.Split(line, " ")[1]
			err = processUnmergedFile(pass, repoRoot, targetRoot, unmergedFilePath)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func processUnmergedFile(pass *analysis.Pass, repoRoot, targetRoot, unmergedFilePath string) error {
	repoPath := path.Join(repoRoot, unmergedFilePath)
	targetPath := path.Join(targetRoot, unmergedFilePath)

	// Find the File struct for the conflicted file we're now processing.
	var conflictFile *token.File
	pass.Fset.Iterate(func(f *token.File) bool {
		if f.Name() == repoPath {
			conflictFile = f
			return false
		}
		return true
	})
	if conflictFile == nil {
		return fmt.Errorf("couldn't find File struct for %v", repoPath)
	}

	// Read content of the conflicted file.
	conflictFileBytes, err := pass.ReadFile(unmergedFilePath)
	if err != nil {
		return err
	}

	// Open the target file for reading, to see where the conflicts are.
	f, err := os.Open(targetPath)
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(f)
	const MAX_CONTEXT_LINES = 3
	var rolling, before, after, oss, enterprise []string
	state := "LOOK_FOR_NEXT_CONFLICT"
	for scanner.Scan() {
		line := scanner.Text()
		switch state {
		case "LOOK_FOR_NEXT_CONFLICT":
			if strings.HasPrefix(line, "<<<<<<< ") {
				state = "IN_ENTERPRISE_LINES"
				// Save the rolling context as 'before'.
				copy(before, rolling)
				rolling = nil
				oss = nil
				enterprise = nil
				after = nil
			} else {
				// Add and maybe rotate rolling context.
				rolling = append(rolling, line)
				if len(rolling) > MAX_CONTEXT_LINES {
					rolling = rolling[1:]
				}

				if oss != nil {
					if len(after) < MAX_CONTEXT_LINES {
						after = append(after, line)
					}
					if len(after) == MAX_CONTEXT_LINES {
						err = processConflict(pass, repoPath, conflictFile, conflictFileBytes, before, oss, enterprise, after)
						if err != nil {
							return err
						}
						oss = nil
					}
				}
			}
		case "IN_ENTERPRISE_LINES":
			if strings.TrimSpace(line) == "=======" {
				state = "IN_OSS_LINES"
			} else {
				enterprise = append(enterprise, line)
			}
		case "IN_OSS_LINES":
			if strings.HasPrefix(line, ">>>>>>> ") {
				state = "LOOK_FOR_NEXT_CONFLICT"
			} else {
				oss = append(oss, line)
			}
		}
	}

	// Handle when we didn't have MAX_CONTEXT_LINES lines after the conflict.
	if oss != nil {
		err = processConflict(pass, repoPath, conflictFile, conflictFileBytes, before, oss, enterprise, after)
		if err != nil {
			return err
		}
	}

	return nil
}

func processConflict(pass *analysis.Pass, repoPath string, conflictFile *token.File, conflictFileBytes []byte, before, oss, enterprise, after []string) error {
	scanner := bufio.NewScanner(bytes.NewReader(conflictFileBytes))
	pattern := []string{}
	pattern = append(pattern, before...)
	pattern = append(pattern, oss...)
	pattern = append(pattern, after...)
	var rolling []string
	lineNumber := 0 // 1-based line number
	for scanner.Scan() {
		lineNumber += 1
		rolling = append(rolling, scanner.Text())
		if len(rolling) > len(pattern) {
			rolling = rolling[1:]
		}
		if len(rolling) == len(pattern) {
			match := true
			for i := range rolling {
				if rolling[i] != pattern[i] {
					match = false
					break
				}
			}
			if match {
				// Imagine lineNumber now is 257,
				// there are 3 lines of BEFORE, 10
				// lines of OSS and 3 lines of AFTER.
				// Line number 257 is the last line of
				// AFTER, so we have:
				//
				// 242 BEFORE 1
				// 243 BEFORE 2
				// 244 BEFORE 3
				// 245 OSS 1
				// 246 OSS 2
				// 247 OSS 3
				// 248 OSS 4
				// 249 OSS 5
				// 250 OSS 6
				// 251 OSS 7
				// 252 OSS 8
				// 253 OSS 9
				// 254 OSS 10
				// 255 AFTER 1
				// 256 AFTER 2
				// 257 AFTER 3
				//
				// We want to mark from LineStart(245)
				// to LineStart(255).
				r := &nmRange{
					pos:
				pass.ReportRangef()
			}
		}
	}

	return nil
}

type nmRange struct {
	pos, end token.Pos
}

func (r *range) Pos() token.Pos {
	return r.pos
}
func (r *range) End() token.Pos {
	return r.end
}

func cleanUpTestBranch(repoRoot, base, testBranch string) error {
	cmd := exec.Command("git", "reset", "--hard", "HEAD")
	cmd.Dir = repoRoot
	_, err := cmd.CombinedOutput()
	if err != nil {
		return err
	}

	cmd = exec.Command("git", "checkout", base)
	cmd.Dir = repoRoot
	_, err = cmd.CombinedOutput()
	if err != nil {
		return err
	}

	cmd = exec.Command("git", "branch", "-D", testBranch)
	cmd.Dir = repoRoot
	_, err = cmd.CombinedOutput()
	if err != nil {
		return err
	}

	return nil
}

func createTestBranch(repoRoot, base, branch string) error {
	cmd := exec.Command("git", "checkout", "-b", branch, base)
	cmd.Dir = repoRoot
	_, err := cmd.CombinedOutput()
	if err != nil {
		return err
	}
	return nil
}

func checkClean(repoRoot string) error {
	cmd := exec.Command("git", "diff", "--stat", "HEAD")
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(out)) != "" {
		return fmt.Errorf("repo %v is not clean:\n%v", repoRoot, string(out))
	}
	return nil
}

func inferTargetRoot(_ *analysis.Pass, _ string) (string, error) {
	return "/home/nell/go/src/github.com/tigera/calico-private", nil
}

func getCurrentPatch(_ *analysis.Pass, repoRoot string) (string, error) {
	cmd := exec.Command("git", "diff", "--merge-base", "origin/master")
	cmd.Dir = repoRoot
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func inferRepoRoot(_ *analysis.Pass) (string, error) {
	return "/home/nell/go/src/github.com/projectcalico/calico", nil
}

const logFileName = "/home/nell/nell-merge.log"

var logFile *os.File

func init() {
	var err error
	logFile, err = os.OpenFile(logFileName, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		panic(err)
	}
}

func log(formatMsg string, args ...any) {
	msg := fmt.Sprintf(formatMsg, args...)
	tm := time.Now().Format("2006-01-02 15:04:05")
	logFile.WriteString(tm + " " + msg + "\n")
}
