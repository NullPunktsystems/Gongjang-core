package main

import (
	"net/mail"
	"strings"
)

// publicEmailProviders lists consumer/free email domains explicitly blocked from
// automatic academic verification even if a sub-pattern ever overlaps.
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

// academicExactDomains maps curated JetBrains swot-compatible university domains
// (particularly DACH, European, and major global institutions) to readable names.
var academicExactDomains = map[string]string{
	// Germany (DACH)
	"tum.de":           "Technical University of Munich",
	"tu-muenchen.de":   "Technical University of Munich",
	"rwth-aachen.de":   "RWTH Aachen University",
	"kit.edu":          "Karlsruhe Institute of Technology",
	"tu-berlin.de":     "Technische Universitaet Berlin",
	"tu-darmstadt.de":  "Technische Universitaet Darmstadt",
	"tu-dresden.de":    "Technische Universitaet Dresden",
	"tu-braunschweig.de": "Technische Universitaet Braunschweig",
	"tu-dortmund.de":   "TU Dortmund University",
	"tu-chemnitz.de":   "Chemnitz University of Technology",
	"tu-clausthal.de":  "Clausthal University of Technology",
	"tu-ilmenau.de":    "Technische Universitaet Ilmenau",
	"tu-kaiserslautern.de": "RPTU Kaiserslautern-Landau",
	"tuhh.de":          "Hamburg University of Technology",
	"lmu.de":           "Ludwig-Maximilians-Universitaet Muenchen",
	"fu-berlin.de":     "Freie Universitaet Berlin",
	"hu-berlin.de":     "Humboldt-Universitaet zu Berlin",
	"fau.de":           "Friedrich-Alexander-Universitaet Erlangen-Nuernberg",
	"rub.de":           "Ruhr-Universitaet Bochum",
	"rptu.de":          "RPTU Kaiserslautern-Landau",
	"ovgu.de":          "Otto von Guericke University Magdeburg",
	"hhu.de":           "Heinrich Heine University Duesseldorf",
	"jlu.de":           "Justus Liebig University Giessen",
	"hm.edu":           "Munich University of Applied Sciences",
	"htw-berlin.de":    "HTW Berlin",
	"beuth-hochschule.de": "Berliner Hochschule fuer Technik",
	"bht-berlin.de":    "Berliner Hochschule fuer Technik",
	"haw-hamburg.de":   "HAW Hamburg",
	"fh-aachen.de":     "FH Aachen",
	"th-koeln.de":      "TH Koeln",
	// Switzerland & Austria
	"ethz.ch":          "ETH Zurich",
	"epfl.ch":          "EPFL",
	"uzh.ch":           "University of Zurich",
	"unibas.ch":        "University of Basel",
	"unibe.ch":         "University of Bern",
	"unige.ch":         "University of Geneva",
	"unil.ch":          "University of Lausanne",
	"unisg.ch":         "University of St. Gallen",
	"zhaw.ch":          "ZHAW Zurich University of Applied Sciences",
	"tuwien.ac.at":     "TU Wien",
	"tugraz.at":        "Graz University of Technology",
	"univie.ac.at":     "University of Vienna",
	"jku.at":           "Johannes Kepler University Linz",
	"uibk.ac.at":       "University of Innsbruck",
	// Benelux, Nordics, France, Italy, Spain, Portugal, UK, Eastern Europe
	"tudelft.nl":       "Delft University of Technology",
	"tue.nl":           "Eindhoven University of Technology",
	"utwente.nl":       "University of Twente",
	"uva.nl":           "University of Amsterdam",
	"vu.nl":            "Vrije Universiteit Amsterdam",
	"uu.nl":            "Utrecht University",
	"rug.nl":           "University of Groningen",
	"leidenuniv.nl":    "Leiden University",
	"kuleuven.be":      "KU Leuven",
	"ugent.be":         "Ghent University",
	"uclouvain.be":     "UCLouvain",
	"kth.se":           "KTH Royal Institute of Technology",
	"chalmers.se":      "Chalmers University of Technology",
	"lu.se":            "Lund University",
	"uu.se":            "Uppsala University",
	"dtu.dk":           "Technical University of Denmark",
	"ku.dk":            "University of Copenhagen",
	"ntnu.no":          "Norwegian University of Science and Technology",
	"uio.no":           "University of Oslo",
	"aalto.fi":         "Aalto University",
	"helsinki.fi":      "University of Helsinki",
	"polytechnique.edu": "Ecole Polytechnique",
	"inria.fr":         "Inria",
	"ens.fr":           "Ecole Normale Superieure",
	"sorbonne-universite.fr": "Sorbonne Universite",
	"universite-paris-saclay.fr": "Universite Paris-Saclay",
	"polimi.it":        "Politecnico di Milano",
	"polito.it":        "Politecnico di Torino",
	"unibo.it":         "University of Bologna",
	"uniroma1.it":      "Sapienza University of Rome",
	"upm.es":           "Universidad Politecnica de Madrid",
	"upc.edu":          "Universitat Politecnica de Catalunya",
	"ub.edu":           "Universitat de Barcelona",
	"ucm.es":           "Universidad Complutense de Madrid",
	"tecnico.ulisboa.pt": "Instituto Superior Tecnico",
	"ox.ac.uk":         "University of Oxford",
	"cam.ac.uk":        "University of Cambridge",
	"imperial.ac.uk":   "Imperial College London",
	"ucl.ac.uk":        "University College London",
	"ed.ac.uk":         "University of Edinburgh",
	"manchester.ac.uk": "University of Manchester",
	"cvut.cz":          "Czech Technical University in Prague",
	"cuni.cz":          "Charles University",
	"pw.edu.pl":        "Warsaw University of Technology",
	"uw.edu.pl":        "University of Warsaw",
	"agh.edu.pl":       "AGH University of Krakow",
	// North America & Global
	"mit.edu":          "Massachusetts Institute of Technology",
	"stanford.edu":     "Stanford University",
	"berkeley.edu":     "University of California, Berkeley",
	"caltech.edu":      "California Institute of Technology",
	"cmu.edu":          "Carnegie Mellon University",
	"harvard.edu":      "Harvard University",
	"princeton.edu":    "Princeton University",
	"yale.edu":         "Yale University",
	"cornell.edu":      "Cornell University",
	"columbia.edu":     "Columbia University",
	"gatech.edu":       "Georgia Institute of Technology",
	"umich.edu":        "University of Michigan",
	"utexas.edu":       "University of Texas at Austin",
	"uwaterloo.ca":     "University of Waterloo",
	"utoronto.ca":      "University of Toronto",
	"ubc.ca":           "University of British Columbia",
	"mcgill.ca":        "McGill University",
}

// academicTLDSuffixes lists recognized academic second-level / top-level suffixes
// following JetBrains swot conventions.
var academicTLDSuffixes = []string{
	".edu",
	".ac.uk",
	".ac.at",
	".ac.jp",
	".ac.kr",
	".ac.in",
	".ac.nz",
	".ac.za",
	".ac.il",
	".ac.be",
	".ac.id",
	".ac.th",
	".edu.au",
	".edu.cn",
	".edu.sg",
	".edu.hk",
	".edu.tw",
	".edu.in",
	".edu.br",
	".edu.mx",
	".edu.pl",
	".edu.es",
	".edu.tr",
	".edu.co",
	".edu.ar",
	".edu.ua",
	".edu.my",
	".edu.ph",
	".edu.vn",
}

// IsAcademicEmail validates an email address against the JetBrains swot-compatible
// academic domain list and returns the matched institution name if recognized.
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

	if _, blocked := publicEmailProviders[domain]; blocked {
		return "", false
	}

	// Check exact domain and parent domains (e.g. cs.tum.de -> tum.de).
	parts := strings.Split(domain, ".")
	for i := 0; i <= len(parts)-2; i++ {
		cand := strings.Join(parts[i:], ".")
		if _, blocked := publicEmailProviders[cand]; blocked {
			return "", false
		}
		if name, found := academicExactDomains[cand]; found {
			return name, true
		}
	}

	// German public university/Fachhochschule naming conventions (uni-*.de, tu-*.de, hs-*.de, fh-*.de, haw-*.de).
	if len(parts) >= 2 && parts[len(parts)-1] == "de" {
		rootLabel := parts[len(parts)-2]
		for _, pfx := range []string{"uni-", "tu-", "hs-", "fh-", "haw-", "th-"} {
			if strings.HasPrefix(rootLabel, pfx) && len(rootLabel) > len(pfx)+1 {
				return rootLabel + ".de", true
			}
		}
	}

	// Standard JetBrains swot academic TLD / second-level domain suffixes.
	for _, sfx := range academicTLDSuffixes {
		if strings.HasSuffix(domain, sfx) && len(domain) > len(sfx)+1 {
			return domain, true
		}
	}

	return "", false
}
