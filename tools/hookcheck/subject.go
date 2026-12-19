package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxSubject = 72

var (
	errEmpty        = errors.New("subject is empty")
	errBlankLine    = errors.New("second line must be blank")
	errTooLong      = errors.New("subject is longer than 72 characters")
	errFullStop     = errors.New("subject ends with a full stop")
	errStyle        = errors.New("unknown style")
	errConventional = errors.New("subject must look like type(scope): description, " +
		"with a type from feat fix docs style refactor perf test build ci chore revert")
	errLower   = errors.New("description must start with a lower case letter")
	errCapital = errors.New("subject must start with a capital letter")
)

func messageLines(message string) []string {
	var lines []string

	for line := range strings.SplitSeq(message, "\n") {
		if !strings.HasPrefix(line, "#") {
			lines = append(lines, strings.TrimRight(line, "\r"))
		}
	}

	return lines
}

func checkSubject(message, style string) error {
	subject, err := checkLayout(messageLines(message))
	if err != nil || subject == "" {
		return err
	}

	switch style {
	case "conventional":
		return checkConventional(subject)
	case "plain":
		return checkPlain(subject)
	default:
		return fmt.Errorf("%w %q", errStyle, style)
	}
}

func checkLayout(lines []string) (string, error) {
	if len(lines) < 1 || lines[0] == "" {
		return "", errEmpty
	}

	subject := lines[0]
	if len(lines) > 1 && lines[1] != "" {
		return "", errBlankLine
	}

	if strings.HasPrefix(subject, "Merge ") || strings.HasPrefix(subject, "Revert \"") {
		return "", nil
	}

	if utf8.RuneCountInString(subject) > maxSubject {
		return "", errTooLong
	}

	if strings.HasSuffix(subject, ".") {
		return "", errFullStop
	}

	return subject, nil
}

func checkConventional(subject string) error {
	pattern := regexp.MustCompile(
		`^(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)` +
			`(\([a-z0-9._/-]+\))?!?: (\S.*)$`,
	)

	match := pattern.FindStringSubmatch(subject)
	if match == nil {
		return errConventional
	}

	first, _ := utf8.DecodeRuneInString(match[3])
	if unicode.IsUpper(first) {
		return errLower
	}

	return nil
}

func checkPlain(subject string) error {
	first, _ := utf8.DecodeRuneInString(subject)
	if !unicode.IsUpper(first) {
		return errCapital
	}

	return nil
}

func runSubject(args []string, out *log.Logger) int {
	if len(args) != 3 || args[0] != "--style" {
		return usage(out)
	}

	data, err := os.ReadFile(args[2]) //nolint:gosec // the hook passes the commit message file
	if err != nil {
		out.Println("subject:", err)

		return exitUsage
	}

	err = checkSubject(string(data), args[1])
	if err != nil {
		out.Println("subject:", err)

		return exitFindings
	}

	return exitOK
}
