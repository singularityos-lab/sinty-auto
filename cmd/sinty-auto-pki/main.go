package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/singularityos-lab/sinty-auto/internal/trust"
)

func usage() {
	fmt.Fprint(os.Stderr, `usage:
  sinty-auto-pki root -out DIR [-name NAME] [-years N]
  sinty-auto-pki request -out DIR -name NAME
  sinty-auto-pki issue -ca DIR -csr FILE -out FILE [-days N]
  sinty-auto-pki issue -authority -ca DIR -csr FILE -out FILE [-years N]
`)
	os.Exit(2)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "sinty-auto-pki:", err)
	os.Exit(1)
}

func write(dir, base string, certOrCSR, key []byte, ext string) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fail(err)
	}
	if err := os.WriteFile(filepath.Join(dir, base+".key"), key, 0o600); err != nil {
		fail(err)
	}
	if err := os.WriteFile(filepath.Join(dir, base+ext), certOrCSR, 0o644); err != nil {
		fail(err)
	}
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	out := fs.String("out", "", "where the result is written")
	ca := fs.String("ca", "", "directory holding ca.crt and ca.key")
	name := fs.String("name", "", "name written into the certificate")
	csr := fs.String("csr", "", "certificate request to sign")
	years := fs.Int("years", 10, "validity of an authority")
	days := fs.Int("days", 825, "validity of an issued certificate")
	asAuthority := fs.Bool("authority", false, "issue a maker authority instead of a device certificate")
	fs.Parse(os.Args[2:])
	authority := func() {
		certPEM, err := os.ReadFile(filepath.Join(*ca, "ca.crt"))
		if err != nil {
			fail(err)
		}
		keyPEM, err := os.ReadFile(filepath.Join(*ca, "ca.key"))
		if err != nil {
			fail(err)
		}
		cert, err := trust.ParseCert(certPEM)
		if err != nil {
			fail(err)
		}
		key, err := trust.ParseKey(keyPEM)
		if err != nil {
			fail(err)
		}
		req, err := os.ReadFile(*csr)
		if err != nil {
			fail(err)
		}
		var c []byte
		if *asAuthority {
			c, err = trust.IssueAuthority(req, cert, key, *years)
		} else {
			c, err = trust.Issue(req, cert, key, *days)
		}
		if err != nil {
			fail(err)
		}
		if err := os.WriteFile(*out, c, 0o644); err != nil {
			fail(err)
		}
	}
	switch os.Args[1] {
	case "root":
		if *out == "" {
			usage()
		}
		if *name == "" {
			*name = "Sinty Car Root"
		}
		c, k, err := trust.NewAuthority(*name, *years, nil, nil)
		if err != nil {
			fail(err)
		}
		write(*out, "ca", c, k, ".crt")
	case "request":
		if *out == "" || *name == "" {
			usage()
		}
		r, k, err := trust.NewRequest(*name)
		if err != nil {
			fail(err)
		}
		write(*out, "device", r, k, ".csr")
	case "issue":
		if *out == "" || *ca == "" || *csr == "" {
			usage()
		}
		authority()
	default:
		usage()
	}
}
