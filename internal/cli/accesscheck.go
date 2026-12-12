package cli

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/network"
)

// AccessCheckCommand implements access-check: it reads the access policy a
// server would be given (-access, -allow, -allow-file), says what each rule
// admits and grants, and reports what can never match, so that a mistake is
// seen before the server starts. With -caller it says how one caller would
// be answered.
type AccessCheckCommand struct {
	access   accessFlags
	aeTitles aeTitlesFlag
	caller   string
	called   string
	out      io.Writer
}

func (c *AccessCheckCommand) Name() string { return "access-check" }
func (c *AccessCheckCommand) Description() string {
	return "Check an access policy (-access, -allow) and print what it admits"
}

func (c *AccessCheckCommand) AddFlags(fs *flag.FlagSet) {
	c.access.add(fs)
	c.aeTitles = newAETitles("STORESCP")
	c.aeTitles.add(fs)
	fs.StringVar(&c.caller, "caller", "",
		"A caller to try, TITLE@ADDRESS (CT1@10.0.0.5): prints whether it is admitted and what it is granted")
	fs.StringVar(&c.called, "called", "", "The AE title -caller calls (default: the first of -aet)")
}

func (c *AccessCheckCommand) Execute(args []string) error {
	fs := flag.NewFlagSet("access-check", flag.ExitOnError)
	c.AddFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	out := c.out
	if out == nil {
		out = os.Stdout
	}
	policy, err := c.access.policy()
	if err != nil {
		return err
	}
	if policy == nil {
		return fmt.Errorf("no policy to check: give -access, -allow or -allow-file")
	}
	describePolicy(out, policy)

	// What the servers of this command line can never match: they answer
	// -aet and verify no user identity.
	server := network.SCPConfig{AETitle: c.aeTitles.primary(), AETitles: c.aeTitles.others()}
	problems := policy.CheckAgainst(server)
	if problems != nil {
		fmt.Fprintf(out, "\nNever matched by a server answering %s:\n", c.aeTitles.describe())
		for _, line := range strings.Split(problems.Error(), "\n") {
			fmt.Fprintf(out, "  %s\n", line)
		}
	}

	if c.caller != "" {
		if err := c.try(out, policy); err != nil {
			return err
		}
	}
	if problems != nil {
		return fmt.Errorf("the policy has rules that can never match")
	}
	return nil
}

// try prints how the policy answers -caller calling -called.
func (c *AccessCheckCommand) try(out io.Writer, policy *network.AccessPolicy) error {
	at := strings.LastIndex(c.caller, "@")
	if at < 0 {
		return fmt.Errorf("-caller %q is not TITLE@ADDRESS", c.caller)
	}
	title, ok := network.CleanAETitle(c.caller[:at])
	if !ok {
		return fmt.Errorf("-caller %q: %q is not an AE title (PS3.5 6.2)", c.caller, c.caller[:at])
	}
	ip := net.ParseIP(c.caller[at+1:])
	if ip == nil {
		return fmt.Errorf("-caller %q: %q is not an IP address", c.caller, c.caller[at+1:])
	}
	called := c.called
	if called == "" {
		called = c.aeTitles.primary()
	}
	req := &network.AssociationRequest{CallingAE: title, CalledAE: called, RemoteAddr: &net.TCPAddr{IP: ip}}
	fmt.Fprintf(out, "\n%s calling %s from %s:\n", title, called, ip)
	if rejection, why := policy.Refusal(req); rejection != nil {
		fmt.Fprintf(out, "  refused, %s (%s)\n", rejection, why)
		return nil
	}
	var rules []string
	for i := range policy.Rules {
		single := network.AccessPolicy{Rules: policy.Rules[i : i+1]}
		if r, _ := single.Refusal(req); r == nil {
			rules = append(rules, ruleLabel(policy, i))
		}
	}
	fmt.Fprintf(out, "  admitted by %s\n", strings.Join(rules, ", "))
	return nil
}

// describePolicy prints each rule: whom it admits, what it grants, where
// a C-MOVE may go, and its limits.
func describePolicy(out io.Writer, p *network.AccessPolicy) {
	for i, rule := range p.Rules {
		fmt.Fprintf(out, "%s\n", strings.ToUpper(ruleLabel(p, i)[:1])+ruleLabel(p, i)[1:])
		row := func(label, value string) { fmt.Fprintf(out, "  %-12s%s\n", label+":", value) }
		if len(rule.CalledAE) > 0 {
			row("Calls to", strings.Join(rule.CalledAE, ", "))
		}
		who := []string{}
		if len(rule.CallingAE) > 0 {
			who = append(who, "calling AE "+strings.Join(rule.CallingAE, ", "))
		}
		if len(rule.Address) > 0 {
			ranges := make([]string, len(rule.Address))
			for j, r := range rule.Address {
				ranges[j] = r.String()
			}
			who = append(who, "from "+strings.Join(ranges, ", "))
		}
		if len(who) == 0 {
			who = append(who, "every caller")
		}
		row("Admits", strings.Join(who, "; "))
		if proof := proofOf(rule); proof != "" {
			row("Proof", proof)
		} else {
			row("Proof", "none: a calling AE title and an address are whatever the caller sends")
		}
		services := make([]string, len(rule.Services))
		for j, s := range rule.Services {
			services[j] = classLabel(string(s))
		}
		row("Grants", strings.Join(services, ", "))
		if dest := moveDestinations(&rule); dest != "" {
			row("C-MOVE to", dest)
		}
		if rule.MaxAssociations > 0 {
			row("Limit", strconv.Itoa(rule.MaxAssociations)+" association(s) at once, its callers together")
		}
	}
	if l := p.Limits; l.PerCallingAE > 0 || l.PerAddress > 0 {
		var limits []string
		if l.PerCallingAE > 0 {
			limits = append(limits, fmt.Sprintf("%d per calling AE title", l.PerCallingAE))
		}
		if l.PerAddress > 0 {
			limits = append(limits, fmt.Sprintf("%d per address", l.PerAddress))
		}
		fmt.Fprintf(out, "Limits: %s, at once\n", strings.Join(limits, ", "))
	}
}

// ruleLabel names a rule as the server's lines do: its description, or
// "rule N".
func ruleLabel(p *network.AccessPolicy, i int) string {
	if d := p.Rules[i].Description; d != "" {
		return fmt.Sprintf("rule %d (%s)", i+1, d)
	}
	return fmt.Sprintf("rule %d", i+1)
}

// proofOf says what a caller must prove to match the rule.
func proofOf(rule network.AccessRule) string {
	var proof []string
	if len(rule.CertificateSubject) > 0 {
		proof = append(proof, "certificate subject "+strings.Join(rule.CertificateSubject, " or "))
	}
	if len(rule.CertificateDNSName) > 0 {
		proof = append(proof, "certificate DNS name "+strings.Join(rule.CertificateDNSName, " or "))
	}
	if len(rule.Identity) > 0 || len(rule.IdentityTypes) > 0 || len(rule.IdentityClaims) > 0 {
		user := "a verified user"
		if len(rule.Identity) > 0 {
			user += " " + strings.Join(rule.Identity, " or ")
		}
		if len(rule.IdentityTypes) > 0 {
			types := make([]string, len(rule.IdentityTypes))
			for j, t := range rule.IdentityTypes {
				types[j] = strconv.Itoa(t)
			}
			user += " of type " + strings.Join(types, ", ")
		} else {
			user += " (not a user name alone)"
		}
		claims := make([]string, 0, len(rule.IdentityClaims))
		for k, v := range rule.IdentityClaims {
			claims = append(claims, k+"="+v)
		}
		slices.Sort(claims)
		if len(claims) > 0 {
			user += " with " + strings.Join(claims, ", ")
		}
		proof = append(proof, user)
	}
	return strings.Join(proof, "; ")
}

// moveDestinations says where the rule's callers may send a C-MOVE
// (network.AccessRule.MoveScope), empty when the rule grants none.
func moveDestinations(rule *network.AccessRule) string {
	anyDest, own, titles := rule.MoveScope()
	switch {
	case anyDest:
		return "any destination the server knows"
	case own:
		return "the caller's own calling AE title only"
	default:
		return strings.Join(titles, ", ")
	}
}
