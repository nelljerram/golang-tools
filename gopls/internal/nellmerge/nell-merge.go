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
	log("Called at %v with %#v", time.Now(), *pass)
	return nil, nil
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
	logFile.WriteString(msg + "\n")
}
