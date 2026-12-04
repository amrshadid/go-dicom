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

// TestHelpRepeatsNoParagraph: no command's -h prints a paragraph of two
// lines or more twice. validate's printed one three times.
func TestHelpRepeatsNoParagraph(t *testing.T) {
	binary := buildCLI(t)
	for _, cmd := range append(allCommands(), &ValidateCommand{}) {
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
