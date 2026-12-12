package dcmstore

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/amrshadid/go-dicom/config"
)

// logf writes one line through the logger ctx carries
// (config.LoggerFromContext), config.Logger when it carries none.
//
// The package wrote through the network package's default logger, a third logging path
// beside config.Logger and the context logger, and one that a server's own
// logger (SCPConfig.Logger, dicomweb.WithLogger) never reached: a store
// behind two servers reported both to the same place. A network handler
// and a DICOMweb request are given a context carrying their server's
// logger, so what the store reports under them goes there; what it reports
// outside a request (Open, a rebuild, a compaction) goes to the logger the
// context it was given carries, config.Logger by default.
func logf(ctx context.Context, level slog.Level, format string, args ...any) {
	if ctx == nil {
		ctx = context.Background()
	}
	logger := config.LoggerFromContext(ctx)
	if !logger.Enabled(ctx, level) {
		return
	}
	logger.Log(ctx, level, fmt.Sprintf(format, args...))
}
