package main

import (
	"fmt"
	"os"
	"strings"
)

type bulkPair struct{ in, out *os.File }

func (b bulkPair) Read(p []byte) (int, error)  { return b.in.Read(p) }
func (b bulkPair) Write(p []byte) (int, error) { return b.out.Write(p) }

func openUSB(spec string) (bulkPair, error) {
	parts := strings.SplitN(spec, ":", 2)
	if len(parts) != 2 {
		return bulkPair{}, fmt.Errorf("expected in:out, got %q", spec)
	}
	in, err := os.Open(parts[0])
	if err != nil {
		return bulkPair{}, err
	}
	out, err := os.OpenFile(parts[1], os.O_WRONLY, 0)
	if err != nil {
		in.Close()
		return bulkPair{}, err
	}
	return bulkPair{in: in, out: out}, nil
}
