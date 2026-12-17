// Command feicraft 启动 FeiCraft 原生应用。
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/qiangyt/FeiCraft/internal/app"
	"github.com/qiangyt/FeiCraft/internal/desktop"
)

func main() {
	os.Exit(runWithSmoke(os.Args[1:], os.Stdout, os.Stderr, start, smoke))
}

func start() error {
	a, err := desktop.New(desktop.Options{})
	if err != nil {
		return err
	}
	return a.Run()
}

func smoke() error {
	a, err := app.New(app.Config{})
	if err != nil {
		return err
	}
	return a.SmokeTest()
}

func run(args []string, stdout, stderr io.Writer, startApp func() error) int {
	return runWithSmoke(args, stdout, stderr, startApp, nil)
}

func runWithSmoke(args []string, stdout, stderr io.Writer, startApp, smokeApp func() error) int {
	if len(args) == 1 {
		switch args[0] {
		case "-version", "--version":
			fmt.Fprintf(stdout, "%s %s\n", app.AppName, app.Version)
			return 0
		case "--smoke-test":
			if smokeApp == nil {
				fmt.Fprintln(stderr, "feicraft: smoke test unavailable")
				return 1
			}
			if err := smokeApp(); err != nil {
				fmt.Fprintf(stderr, "feicraft: smoke test: %v\n", err)
				return 1
			}
			fmt.Fprintln(stdout, "smoke test passed")
			return 0
		case "-h", "--help", "help":
			fmt.Fprintln(stdout, "Usage: feicraft [-version|--help|--smoke-test]")
			fmt.Fprintln(stdout, "Starts the native UI; WebView is used only for Feishu sign-in.")
			return 0
		}
	}
	if len(args) != 0 {
		fmt.Fprintf(stderr, "unknown option: %s\n", args[0])
		return 2
	}
	if err := startApp(); err != nil {
		fmt.Fprintf(stderr, "feicraft: %v\n", err)
		return 1
	}
	return 0
}
