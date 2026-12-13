// Package config holds the library's global settings: the validation modes
// that decide what happens to text a character set cannot carry, and the
// logger the library writes its warnings to.
//
// # What it controls
//
//   - Validation modes. ReadingValidationMode and WritingValidationMode
//     (IGNORE, WARN, RAISE) decide what the character set code does with a
//     value it cannot decode or encode: go on silently, log a warning and go
//     on, or return an error. A context can override them for one operation
//     ([WithReadingValidationMode], [StrictReading], ...); without one, the
//     global setting applies. [dataelem.DataElement.ValidateWithConfig] uses
//     them too.
//   - Logging. [SetLogger] and [SetDebug] set where library warnings go; they
//     are safe to call while the library logs.
//
// Everything else in [Settings] (the data type, VR handling and I/O settings,
// and the two behavior modes) is kept so programs that set it still compile,
// but nothing in the library reads it: setting it changes no behavior. Those
// fields and their methods are marked Deprecated. The same is true of the
// pixel data handler registry ([RegisterPixelDataHandler] and the rest):
// pixel data is decoded by the codecs chosen from the transfer syntax in
// package dataset, and nothing consults the registry.
//
// # Thread safety
//
// Settings are guarded by a sync.RWMutex, so they may be read and set from
// several goroutines:
//
//	config.Get().SetReadingValidationMode(config.RAISE)
//	mode := config.Get().GetReadingValidationMode()
//
// # Context overrides
//
// For one operation, without changing the global state:
//
//	ctx := config.WithReadingValidationMode(context.Background(), config.RAISE)
//	mode := config.ReadingValidationModeFromContext(ctx)  // RAISE
//	global := config.Get().GetReadingValidationMode()     // unchanged
//
// [StrictReading], [StrictWriting], [StrictValidation] and
// [DisableValueValidation] are shorthands for the common cases.
//
// The functions that read these settings from a context are named in two
// ways. XWithContext (charset.DecodeBytesWithContext,
// dataset.Dataset.AddWithContext and the rest) reads the settings and the
// logger and does not watch the context for cancellation. XContext
// (compress.DeflateFrameContext, a decoder's DecompressFrameContext) also
// stops when the context is done. No new XWithContext name is added.
//
// # Validation modes
//
//   - IGNORE: accept the value as it is, silently
//   - WARN: log a warning and go on (the default)
//   - RAISE: return an error
//
// # Logging
//
//	config.SetDebug(true, os.Stderr) // debug output to stderr
//	config.SetLogger(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
//	if config.IsDebugging() {
//	    // ...
//	}
//
// # Reset
//
// [Reset] restores every setting to its default; it is meant for tests.
//
// # Defaults
//
// Both validation modes are WARN, and the logger writes warnings and above
// to stderr (see [Logger]). The deprecated settings keep their old defaults, so
// a program that reads them back sees what it always saw.
//
// # Order of precedence
//
// A mode set in the operation's context wins over the global setting:
//
//	ctx := config.StrictValidation(context.Background())
//	ctx = config.WithReadingValidationMode(ctx, config.IGNORE)
//	// reading: IGNORE; writing: RAISE
package config
