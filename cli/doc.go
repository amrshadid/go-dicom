// Package cli is what remains of the go-dicom command line's implementation
// where 1.12 had it: aliases of the names it exported then.
//
// Deprecated: the command's implementation is in internal/cli, which no
// program outside this module can import. Package cli was never part of the
// library's API (its comment said so, and the 1.x promise covers the library
// packages); its names stay here as aliases so a program that imported it
// still builds, and will go in a later major version. What is stable is the
// command itself, its flags and output, documented in docs/cli. A program
// that needs what a command does uses the library package the command is
// built on (dataset, filereader, filewriter, network, dicomweb, dcmstore and
// the rest). Commands added since 1.12 have no alias here.
package cli
