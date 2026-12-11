package network

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

// discardStore reads each C-STORE data set to its end and keeps nothing,
// counting the bytes it read.
type discardStore struct {
	BaseHandler
	read chan int64
}

func (d *discardStore) HandleCStoreStream(_ context.Context, _ *CStoreRequest, _ string, data io.Reader) (*CStoreResponse, error) {
	n, err := io.Copy(io.Discard, data)
	d.read <- n
	if err != nil {
		return nil, err
	}
	return &CStoreResponse{Status: StatusSuccess}, nil
}

// zeros is n zero bytes, read without holding them.
type zeros struct{ n int64 }

func (z *zeros) Read(p []byte) (int, error) {
	if z.n <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > z.n {
		p = p[:z.n]
	}
	clear(p)
	z.n -= int64(len(p))
	return len(p), nil
}

// TestAZeroSCPConfigIsBounded: an SCP configured with nothing but its title
// serves DefaultMaxAssociations at once and refuses the next caller as a
// full server does (PS3.8 Table 9-21), and aborts a peer sending a data set
// past DefaultMaxDataSetSize. Both were unbounded by default.
func TestAZeroSCPConfigIsBounded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	handler := &discardStore{read: make(chan int64, 1)}
	server, err := StartServer(ctx, SCPConfig{AETitle: "BOUNDED", BindAddress: "127.0.0.1"}, handler)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop()

	t.Run("association N+1", func(t *testing.T) {
		var held []*SCU
		defer func() {
			for _, scu := range held {
				_ = scu.Release(context.Background())
			}
		}()
		for i := range DefaultMaxAssociations {
			scu := NewSCU(SCUConfig{CallingAE: "MANY", CalledAE: "BOUNDED", Address: server.Addr()})
			if err := scu.Associate(ctx, DefaultVerificationContexts()); err != nil {
				t.Fatalf("association %d of %d: %v", i+1, DefaultMaxAssociations, err)
			}
			held = append(held, scu)
		}
		over := NewSCU(SCUConfig{CallingAE: "MANY", CalledAE: "BOUNDED", Address: server.Addr()})
		err := over.Associate(ctx, DefaultVerificationContexts())
		var rj *AssociationError
		if !errors.As(err, &rj) || rj.Result != RJResultRejectedTransient || rj.Source != RJSourceServiceProviderPresentation || rj.Reason != 2 {
			if err == nil {
				_ = over.Release(ctx)
			}
			t.Fatalf("association %d: %v, want rejected-transient, local-limit-exceeded", DefaultMaxAssociations+1, err)
		}
	})

	t.Run("data set past the default", func(t *testing.T) {
		if testing.Short() {
			t.Skip("sends 2 GiB over the loopback")
		}
		scu := NewSCU(SCUConfig{CallingAE: "BIG", CalledAE: "BOUNDED", Address: server.Addr(),
			Network: NetworkConfig{MaxPDUSize: 1 << 20}})
		if err := scu.Associate(ctx, []PresentationContextItem{
			{ID: 1, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		}); err != nil {
			t.Fatal(err)
		}
		_, err := scu.StoreStream(ctx, StoreStreamRequest{
			SOPClassUID: CTImageStorageUID, SOPInstanceUID: "1.2.3.4",
			TransferSyntaxUID: ExplicitVRLittleEndianUID, DataSet: &zeros{n: DefaultMaxDataSetSize + 1 + 1<<20},
		})
		if err == nil {
			t.Fatal("a data set past DefaultMaxDataSetSize was stored")
		}
		select {
		case n := <-handler.read:
			if n > DefaultMaxDataSetSize {
				t.Errorf("the handler read %d bytes, past the default bound %d", n, int64(DefaultMaxDataSetSize))
			}
		case <-time.After(30 * time.Second):
			t.Fatal("the handler did not end")
		}
	})
}

// TestUnlimitedLiftsTheDefaults: Unlimited removes each bound applyDefaults
// would set.
func TestUnlimitedLiftsTheDefaults(t *testing.T) {
	c := SCPConfig{MaxAssociations: Unlimited, Network: NetworkConfig{MaxDataSetSize: Unlimited, WriteTimeout: Unlimited}}
	c.applyDefaults()
	if c.MaxAssociations != Unlimited || c.Network.MaxDataSetSize != Unlimited || c.Network.WriteTimeout != Unlimited {
		t.Errorf("Unlimited was replaced: %+v", c)
	}
	if NewSCP(c).assocSlots != nil {
		t.Error("an SCP with MaxAssociations Unlimited bounds its associations")
	}
	var zero SCPConfig
	zero.applyDefaults()
	if zero.MaxAssociations != DefaultMaxAssociations || zero.Network.MaxDataSetSize != DefaultMaxDataSetSize ||
		zero.Network.WriteTimeout != DefaultWriteTimeout {
		t.Errorf("a zero SCPConfig took %d, %d, %v", zero.MaxAssociations, zero.Network.MaxDataSetSize, zero.Network.WriteTimeout)
	}
}
