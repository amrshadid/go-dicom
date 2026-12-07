package cli

import (
	"errors"
	"flag"

	"github.com/amrshadid/go-dicom/network"
)

// identityFlags are the User Identity options every command that associates
// takes (PS3.7 D.3.3.7), named as DCMTK names them.
type identityFlags struct {
	user, password, jwt string
	positiveResponse    bool
}

// add registers the User Identity options.
func (f *identityFlags) add(fs *flag.FlagSet) {
	fs.StringVar(&f.user, "user", "", "User name to present to the peer (User Identity Negotiation); with -password, a user name and password")
	fs.StringVar(&f.password, "password", "", "Password for -user. It crosses the connection in clear: use it with -tls")
	fs.StringVar(&f.jwt, "jwt", "", "JSON Web Token to present to the peer, instead of -user")
	fs.BoolVar(&f.positiveResponse, "pos-response", false, "Ask the peer to confirm the identity; the association fails without the confirmation")
}

// negotiation returns the User Identity item the options describe, or nil
// when they name none.
func (f *identityFlags) negotiation() (*network.UserIdentityNegotiation, error) {
	var id *network.UserIdentityNegotiation
	switch {
	case f.jwt != "" && (f.user != "" || f.password != ""):
		return nil, errors.New("-jwt and -user are two identities; give one")
	case f.password != "" && f.user == "":
		return nil, errors.New("-password needs -user")
	case f.jwt != "":
		id = network.JWTIdentity(f.jwt)
	case f.password != "":
		id = network.PasswordIdentity(f.user, f.password)
	case f.user != "":
		id = network.UsernameIdentity(f.user)
	case f.positiveResponse:
		return nil, errors.New("-pos-response needs -user or -jwt")
	default:
		return nil, nil
	}
	id.PositiveResponseRequested = f.positiveResponse
	return id, nil
}

// extendedNegotiation is the SCUConfig.ExtendedNegotiation that carries id
// alone, or nil for none.
func extendedNegotiation(id *network.UserIdentityNegotiation) *network.ExtendedNegotiation {
	if id == nil {
		return nil
	}
	return &network.ExtendedNegotiation{UserIdentity: id}
}

// checkIdentityResponse is the error for an association whose peer did not
// confirm an identity that -pos-response asked it to, or nil.
func checkIdentityResponse(id *network.UserIdentityNegotiation, scu *network.SCU) error {
	if id == nil || !id.PositiveResponseRequested {
		return nil
	}
	if _, ok := scu.Association().UserIdentityResponse(); !ok {
		return errors.New("the peer accepted the association without confirming the user identity -pos-response asked it to")
	}
	return nil
}
