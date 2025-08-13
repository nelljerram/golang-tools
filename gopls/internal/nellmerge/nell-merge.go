// Copyright 2023 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package appends defines an Analyzer that detects
// if there is only one variable in append.
package nellmerge

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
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

	return nil, nil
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
