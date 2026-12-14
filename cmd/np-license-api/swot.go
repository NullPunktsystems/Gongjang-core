package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"net/mail"
	"strings"
	"sync"
)

// swotDomainsGZ embeds the full upstream JetBrains swot academic domain database
// (https://github.com/JetBrains/swot, MIT License): lib/domains/**, stoplist.txt,
// and tlds.txt packed as gzipped TSV (T\t<tld>, S\t<stoplist>, D\t<domain>\t<institution>).
//
//go:embed swot_domains.tsv.gz
var swotDomainsGZ []byte

type swotIndex struct {
	domains  map[string]string
	stoplist map[string]struct{}
	tlds     map[string]struct{}
}

var (
	swotOnce sync.Once
	swotDB   *swotIndex
)

// publicEmailProviders lists consumer/free email domains always rejected even if
// not listed in upstream stoplist.txt.
var publicEmailProviders = map[string]struct{}{
	"gmail.com":      {},
	"googlemail.com": {},
	"yahoo.com":      {},
	"yahoo.de":       {},
	"outlook.com":    {},
	"hotmail.com":    {},
	"live.com":       {},
	"icloud.com":     {},
	"me.com":         {},
	"proton.me":      {},
	"protonmail.com": {},
	"gmx.de":         {},
	"gmx.net":        {},
	"web.de":         {},
	"t-online.de":    {},
	"aol.com":        {},
	"mail.com":       {},
	"zoho.com":       {},
	"yandex.com":     {},
	"fastmail.com":   {},
	"hey.com":        {},
}

func loadSwotIndex() *swotIndex {
	swotOnce.Do(func() {
		idx := &swotIndex{
			domains:  make(map[string]string, 28000),
			stoplist: make(map[string]struct{}, 2000),
			tlds:     make(map[string]struct{}, 128),
		}
		gz, err := gzip.NewReader(bytes.NewReader(swotDomainsGZ))
		if err != nil {
			swotDB = idx
			return
		}
		defer func() { _ = gz.Close() }()

		sc := bufio.NewScanner(gz)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if len(line) < 3 || line[1] != '\t' {
				continue
			}
			switch line[0] {
			case 'T':
				idx.tlds[line[2:]] = struct{}{}
			case 'S':
				idx.stoplist[line[2:]] = struct{}{}
			case 'D':
				dom, inst, ok := strings.Cut(line[2:], "\t")
				if ok && dom != "" {
					idx.domains[dom] = inst
				}
			}
		}
		swotDB = idx
	})
	return swotDB
}

// SwotStats returns the counts of embedded upstream JetBrains swot entries.
func SwotStats() (domains, stoplist, tlds int) {
	idx := loadSwotIndex()
	return len(idx.domains), len(idx.stoplist), len(idx.tlds)
}

// IsAcademicEmail validates an email address against the full embedded upstream
// JetBrains swot database (stoplist, 26k+ university domains, and academic TLDs)
// and returns the matched institution name if recognized.
func IsAcademicEmail(rawEmail string) (institution string, ok bool) {
	trimmed := strings.TrimSpace(rawEmail)
	if trimmed == "" {
		return "", false
	}
	addr, err := mail.ParseAddress(trimmed)
	if err != nil || addr == nil {
		return "", false
	}
	email := strings.ToLower(strings.TrimSpace(addr.Address))
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at >= len(email)-1 {
		return "", false
	}
	domain := strings.TrimSuffix(email[at+1:], ".")
	if domain == "" || !strings.Contains(domain, ".") || strings.Contains(domain, "..") {
		return "", false
	}

	idx := loadSwotIndex()
	parts := strings.Split(domain, ".")

	// 1. Check public providers & upstream stoplist on domain and all parent suffixes.
	for i := 0; i <= len(parts)-2; i++ {
		cand := strings.Join(parts[i:], ".")
		if _, blocked := publicEmailProviders[cand]; blocked {
			return "", false
		}
		if _, stopped := idx.stoplist[cand]; stopped {
			return "", false
		}
	}

	// 2. Match exact or parent academic institution domain from lib/domains/**.
	for i := 0; i <= len(parts)-2; i++ {
		cand := strings.Join(parts[i:], ".")
		if inst, found := idx.domains[cand]; found {
			return inst, true
		}
	}

	// 3. Match academic TLD / second-level TLD from tlds.txt (requiring at least one subdomain label).
	for i := 1; i < len(parts); i++ {
		cand := strings.Join(parts[i:], ".")
		if _, isTLD := idx.tlds[cand]; isTLD {
			return domain, true
		}
	}

	return "", false
}
