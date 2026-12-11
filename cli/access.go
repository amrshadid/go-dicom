package cli

import (
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/uid"
)

// accessFlags are who a server command admits and what each caller may do:
// -allow and -allow-file, which admit callers to every service, and
// -access, a policy file (network.ReadAccessPolicy) that grants services
// rule by rule. Both are written into one network.AccessPolicy, the rules
// of each granting together. -allow-any lets a server start open, which it
// otherwise refuses to.
type accessFlags struct {
	allow    allowFlag
	file     string
	allowAny bool

	// The server's own bounds (network.SCPConfig.MaxAssociations,
	// NetworkConfig.MaxDataSetSize and WriteTimeout): zero keeps the
	// library's default, -1 removes the bound.
	maxAssociations int
	maxDataSetSize  int64
	writeTimeout    time.Duration
}

func (a *accessFlags) add(fs *flag.FlagSet) {
	a.allow.add(fs)
	fs.StringVar(&a.file, "access", "",
		"An access policy file, JSON: rules granting services (storage, find, move, get, worklist, "+
			"commitment, mpps, ian, ups-push, ups-pull, ups-watch, ups-event, ups-query, all, or SOP class "+
			"UIDs) to callers by called and calling AE title, address, verified client certificate and "+
			"user identity, with C-MOVE destinations and limits per caller. Joined with -allow, whose "+
			"callers are granted everything. Check one with go-dicom access-check")
	fs.BoolVar(&a.allowAny, "allow-any", false,
		"Start even though anyone who can reach the port may associate: without -tls, on an address "+
			"other than the loopback, with neither -allow nor -access, the server refuses to start")
	fs.IntVar(&a.maxAssociations, "max-associations", 0,
		fmt.Sprintf("Associations served at once; a caller over it is told to try later (0: %d, -1: no limit)",
			network.DefaultMaxAssociations))
	fs.Int64Var(&a.maxDataSetSize, "max-dataset-size", 0,
		fmt.Sprintf("Bytes of one received data set; a peer sending more is aborted (0: %d, 2 GiB; -1: no limit)",
			int64(network.DefaultMaxDataSetSize)))
	fs.DurationVar(&a.writeTimeout, "write-timeout", 0,
		fmt.Sprintf("How long each PDU has to be written to a peer that has stopped reading (0: %v; -1ns: no limit)",
			network.DefaultWriteTimeout))
}

// policy is the access policy the flags write, nil when they write none.
func (a *accessFlags) policy() (*network.AccessPolicy, error) {
	p := a.allow.policy()
	if a.file == "" {
		return p, nil
	}
	f, err := os.Open(a.file)
	if err != nil {
		return nil, fmt.Errorf("-access: %v", err)
	}
	defer func() { _ = f.Close() }()
	read, err := network.ReadAccessPolicy(&limitedReader{r: f, n: maxAllowFile + 1})
	if err != nil {
		return nil, fmt.Errorf("-access %s: %v", a.file, err)
	}
	if p != nil {
		read.Rules = append(read.Rules, p.Rules...)
	}
	return read, nil
}

// source names the flags a refusal was decided by, for the line printed.
func (a *accessFlags) source() string {
	allow := a.allow.policy() != nil
	switch {
	case allow && a.file != "":
		return "-allow and -access"
	case a.file != "":
		return "-access"
	default:
		return "-allow"
	}
}

// apply sets cfg.Access from the flags, after refusing to start a server
// anyone could associate with: plain TCP (no TLS) on an address other than
// the loopback, with no policy, unless -allow-any says so. The listener's
// address is cfg.BindAddress, every interface when empty. Each refusal is
// printed from the policy's events, which apply adds to cfg.Events: a
// command prints its own lines and not the library's log (#283), so without
// them a refused caller would leave no trace on the server's side.
func (a *accessFlags) apply(cfg *network.SCPConfig) error {
	cfg.MaxAssociations = a.maxAssociations
	cfg.Network.MaxDataSetSize = a.maxDataSetSize
	cfg.Network.WriteTimeout = a.writeTimeout
	policy, err := a.policy()
	if err != nil {
		return err
	}
	if policy == nil && cfg.TLS == nil && !a.allowAny && !loopbackOnly(cfg.BindAddress) {
		where := "every interface"
		if cfg.BindAddress != "" {
			where = cfg.BindAddress
		}
		return fmt.Errorf("listening on %s over plain TCP with neither -allow nor -access, anyone who "+
			"can reach the port may associate; give -allow or -access, -tls, -bind 127.0.0.1, or "+
			"-allow-any to start open anyway", where)
	}
	if policy == nil {
		return nil
	}
	cfg.Access = policy
	// The library logs these, and a command prints its own lines (#283).
	if problems := policy.CheckAgainst(*cfg); problems != nil {
		fmt.Printf("Warning: the access policy has rules this server can never match:\n")
		for _, line := range strings.Split(problems.Error(), "\n") {
			fmt.Printf("  %s\n", line)
		}
	}
	if cfg.Events == nil {
		cfg.Events = network.NewEventManager()
	}
	source := a.source()
	cfg.Events.On(network.EVTAccessRefused, func(e *network.Event) { printAccessRefusal(e, source) })
	return nil
}

// print writes the banner lines for the flags, the label padded to width:
// the -allow list as it was read, and the -access file.
func (a *accessFlags) print(width int) {
	if allowed := a.allow.describe(); allowed != "" {
		fmt.Printf("  %-*s%s\n", width, "Allow:", allowed)
	}
	if a.file != "" {
		fmt.Printf("  %-*s%s\n", width, "Access:", a.file)
	}
	if a.allowAny {
		fmt.Printf("  %-*s%s\n", width, "Open:", "-allow-any: any caller that names an AE title may associate")
	}
}

// loopbackOnly reports whether a listen address (SCPConfig.BindAddress)
// reaches this machine only.
func loopbackOnly(bind string) bool {
	host := strings.Trim(strings.TrimSpace(bind), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// printAccessRefusal prints what the access policy refused, one line for
// each refusal.
func printAccessRefusal(e *network.Event, source string) {
	d := e.Access
	if d == nil {
		return
	}
	switch d.Stage {
	case network.AccessStageAssociation:
		fmt.Printf("Refused %q from %s: %s on %s\n", e.RemoteAE, e.RemoteAddr, d.Reason, source)
	case network.AccessStageContext:
		fmt.Printf("Refused %s to %q from %s: %s on %s\n", classLabel(d.AbstractSyntax), e.RemoteAE, e.RemoteAddr, d.Reason, source)
	case network.AccessStageMoveDestination:
		fmt.Printf("Refused a C-MOVE to %q from %q at %s: %s on %s\n", d.MoveDestination, e.RemoteAE, e.RemoteAddr, d.Reason, source)
	default:
		fmt.Printf("Refused a request (command 0x%04X, %s) from %q at %s: %s on %s\n",
			d.Command, classLabel(d.AbstractSyntax), e.RemoteAE, e.RemoteAddr, d.Reason, source)
	}
}

// classLabel names a SOP class by its PS3.6 name, or its UID when the
// registry has none.
func classLabel(sopClass string) string {
	if info := uid.GetUIDInfo(sopClass); info != nil && info.Name != "" {
		return info.Name
	}
	return sopClass
}
