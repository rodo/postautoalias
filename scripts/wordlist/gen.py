#!/usr/bin/env python3
"""Generate internal/wordlist/fr.txt from Lexique 3.83.

Keeps French common nouns (cgram NOM), lemma form, not plural, of 3 to 6
letters once accents are removed (ASCII a-z only), whose summed lemma
frequency (films + books, per million) is >= MIN_FREQ, minus the words listed
in exclude.txt.

Usage:
    curl -LO http://www.lexique.org/databases/Lexique383/Lexique383.zip
    unzip Lexique383.zip
    python3 scripts/wordlist/gen.py Lexique383/Lexique383.tsv > internal/wordlist/fr.txt

Source: Lexique 3.83 (New, Pallier et al., http://www.lexique.org),
licensed CC BY-SA 4.0. The generated list is distributed under the same
license (see internal/wordlist/NOTICE).
"""
import csv
import os
import re
import sys
import unicodedata

MIN_FREQ = 3.0
WORD_RE = re.compile(r"[a-z]{3,6}")


def ascii_fold(s):
    s = s.replace("œ", "oe").replace("æ", "ae")
    return "".join(c for c in unicodedata.normalize("NFD", s)
                   if unicodedata.category(c) != "Mn")


def load_exclude(path):
    out = set()
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.split("#", 1)[0]
            out.update(line.split())
    return out


def main(tsv):
    exclude = load_exclude(os.path.join(os.path.dirname(__file__), "exclude.txt"))
    freq = {}
    with open(tsv, encoding="utf-8") as f:
        for row in csv.DictReader(f, delimiter="\t", quoting=csv.QUOTE_NONE):
            if row["cgram"] != "NOM" or row["ortho"] != row["lemme"] or row["nombre"] == "p":
                continue
            w = ascii_fold(row["ortho"].lower())
            if not WORD_RE.fullmatch(w):
                continue
            fr = float(row["freqlemfilms2"] or 0) + float(row["freqlemlivres"] or 0)
            freq[w] = max(freq.get(w, 0.0), fr)
    words = sorted(w for w, v in freq.items() if v >= MIN_FREQ and w not in exclude)
    sys.stdout.write("\n".join(words) + "\n")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("usage: gen.py Lexique383.tsv > internal/wordlist/fr.txt")
    main(sys.argv[1])
