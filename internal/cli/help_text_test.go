package cli

import (
	"os/exec"
	"strings"
	"testing"
)

// helpText is a command's -h, from the built binary.
func helpText(t *testing.T, binary, command string) string {
	t.Helper()
	out, err := exec.Command(binary, command, "-h").CombinedOutput()
	if err != nil {
		t.Fatalf("%s -h: %v\n%s", command, err, out)
	}
	return string(out)
}

// TestEveryCommandAnswersHelpOnStdout: -h and --help, asked of any command,
// print that command's help on standard output and exit 0. help -h printed
// "Error: help: failed to parse flags: flag: help requested" and exited 1,
// and the network commands printed their usage on standard error, so
// `go-dicom echoscu -h | less` showed nothing.
func TestEveryCommandAnswersHelpOnStdout(t *testing.T) {
	t.Parallel()
	binary := buildCLI(t)
	for _, cmd := range allCommands() {
		for _, flagName := range []string{"-h", "--help"} {
			var stdout, stderr strings.Builder
			run := exec.Command(binary, cmd.Name(), flagName)
			run.Stdout, run.Stderr = &stdout, &stderr
			if err := run.Run(); err != nil {
				t.Errorf("%s %s: %v\n%s", cmd.Name(), flagName, err, stderr.String())
				continue
			}
			if stderr.Len() != 0 {
				t.Errorf("%s %s wrote to standard error:\n%s", cmd.Name(), flagName, stderr.String())
			}
			// Help names the command, and says how it is used.
			out := stdout.String()
			if !strings.Contains(out, cmd.Name()) || !strings.Contains(strings.ToLower(out), "usage") {
				t.Errorf("%s %s printed no help on standard output:\n%s", cmd.Name(), flagName, out)
			}
		}
	}
}

// TestDecompressHelpNamesJPEGXL: decompress decodes JPEG XL, and its help
// says so.
func TestDecompressHelpNamesJPEGXL(t *testing.T) {
	if help := helpText(t, buildCLI(t), "decompress"); !strings.Contains(help, "JPEG XL") {
		t.Errorf("decompress -h does not name JPEG XL:\n%s", help)
	}
}

// TestHelpRepeatsNoParagraph: no command's -h prints a paragraph of two
// lines or more twice. validate's printed one three times.
func TestHelpRepeatsNoParagraph(t *testing.T) {
	t.Parallel()
	binary := buildCLI(t)
	for _, cmd := range allCommands() {
		if cmd.Name() == "help" {
			continue // help is the help; it takes no -h
		}
		help := helpText(t, binary, cmd.Name())
		seen := map[string]bool{}
		for _, para := range strings.Split(help, "\n\n") {
			para = strings.TrimSpace(para)
			if strings.Count(para, "\n") < 1 {
				continue
			}
			if seen[para] {
				t.Errorf("%s -h repeats:\n%s", cmd.Name(), para)
			}
			seen[para] = true
		}
	}
}
