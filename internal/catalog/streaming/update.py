"""Build the bundled CC0 work indexes from Wikidata. Run manually, never on app startup."""
import argparse
from collections import Counter, defaultdict
import gzip
import json
from pathlib import Path
import re
import subprocess
import time
from urllib.parse import urlencode

OUTPUT = Path(__file__).resolve().parent / "data"
PLATFORMS = {
    "netflix": (r"[1-9][0-9]{0,15}", "Q907311"),
    "apple-tv": (r"umc\.cmc\.[a-zA-Z0-9]{1,64}", "Q62446736"),
    "disney-plus": (r"entity-[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}", "Q54958752"),
}
# Apple also lists other networks' shows in the TV app. Require Apple as
# broadcaster or distributor for inclusion in the Apple TV index.
APPLE = """VALUES ?source { wd:Q62446736 wd:Q312 }
?s wdt:P449|wdt:P750 ?source ;"""
SUBJECTS = """{ SELECT DISTINCT ?s WHERE {
  { ?s wdt:P1874 ?id . } UNION { ?s wdt:P13902 ?id . }
  UNION { %s wdt:P9751|wdt:P9586 ?id . }
} }""" % APPLE
QUERIES = {
    "names": SUBJECTS + """
        OPTIONAL { ?s rdfs:label ?mul FILTER(LANG(?mul)="mul") }
        OPTIONAL { ?s rdfs:label ?hans FILTER(LANG(?hans)="zh-hans") }
        OPTIONAL { ?s rdfs:label ?cn FILTER(LANG(?cn)="zh-cn") }""",
    "popularity": SUBJECTS + """
        OPTIONAL { ?s wikibase:sitelinks ?links . }
        OPTIONAL { ?s wdt:P571 ?inception . }""",
    "originals": """VALUES ?source { wd:Q907311 wd:Q54958752 }
        VALUES ?property { wdt:P449 wdt:P750 }
        ?s ?property ?source .""",
}
SOURCES = [
    ("netflix", "movie", "nm", "?s wdt:P1874 ?id ; wdt:P4947 ?tmdb ; wdt:P345 ?imdb ."),
    ("netflix", "tv", "netflixshows", "?s wdt:P1874 ?id ; wdt:P4983 ?tmdb ; wdt:P345 ?imdb ."),
    ("apple-tv", "movie", "am", APPLE + " wdt:P9586 ?id ; wdt:P4947 ?tmdb ."),
    ("apple-tv", "tv", "as", APPLE + " wdt:P9751 ?id ; wdt:P4983 ?tmdb ."),
    ("disney-plus", "", "disney", """?s wdt:P13902 ?id .
        OPTIONAL { ?s wdt:P4947 ?movie . } OPTIONAL { ?s wdt:P4983 ?series . }"""),
]
for platform, kind, key, pattern in SOURCES:
    QUERIES[key] = pattern + """
        OPTIONAL { ?s rdfs:label ?en FILTER(LANG(?en)="en") }
        OPTIONAL { ?s rdfs:label ?zh FILTER(LANG(?zh)="zh") }
        OPTIONAL { ?s wdt:P577 ?date . }"""
    if platform != "netflix":
        QUERIES[key] += " OPTIONAL { ?s wdt:P345 ?imdb . }"
    if kind != "movie":
        QUERIES[key] += " OPTIONAL { ?s wdt:P580 ?start . }"


def results(name, cache):
    if cache:
        raw = (cache / (name + ".json")).read_bytes()
    else:
        time.sleep(6)
        query = "SELECT * WHERE {\n" + QUERIES[name] + "\n} LIMIT 150000"
        url = "https://query.wikidata.org/sparql?" + urlencode({"query": query, "format": "json"})
        raw = subprocess.check_output([
            "curl", "--fail", "--silent", "--show-error", "--compressed", "--max-time", "120", "--retry", "2",
            "-A", "BeePlayer/1.0 (https://github.com/nexmoe/BeePlayer; index refresh)", url,
        ])
    bindings = json.loads(raw)["results"]["bindings"]
    if not 0 < len(bindings) < 150000:
        raise ValueError(f"empty or truncated response for {name}")
    for entry in bindings:
        yield {k: v["value"] for k, v in entry.items()}


def title(raw):
    text = " ".join(raw.split())
    return text if len(text.encode()) <= 1024 and text.isprintable() else ""


def build(cache):
    names = {r["s"]: r for r in results("names", cache)}
    stats = {r["s"]: r for r in results("popularity", cache)}
    broadcasts = {(r["s"], r["source"].split("/")[-1]) for r in results("originals", cache)
                  if r["property"].endswith("/P449")}
    for platform, (pattern, network) in PLATFORMS.items():
        works = defaultdict(dict)
        for brand, kind, key, _ in SOURCES:
            if brand != platform:
                continue
            for row in results(key, cache):
                qid = row["s"]
                if not kind and bool(row.get("movie")) == bool(row.get("series")):
                    continue
                media = kind or ("movie" if "movie" in row else "tv")
                tmdb = row.get("tmdb") if kind else row.get("movie") or row.get("series")
                imdb = row.get("imdb", "")
                if not re.fullmatch(pattern, row["id"]) or not re.fullmatch("[1-9][0-9]{0,15}", tmdb or ""):
                    continue
                if imdb and not re.fullmatch("tt[0-9]{1,16}", imdb):
                    continue
                code = (media + "/" + tmdb, imdb, row["id"])
                stats_row, labels = stats.get(qid, {}), names.get(qid, {})
                en = title(row.get("en") or labels.get("mul", ""))
                zh = title(labels.get("cn") or labels.get("hans") or row.get("zh", ""))
                if not (en or zh):
                    continue
                year = (row.get("start") or row.get("date") or stats_row.get("inception", ""))[:4]
                year = int(year) if year.isdigit() and 1870 <= int(year) < 2100 else 0
                old = works[qid].get(code)
                if old and old[0] and (not year or old[0] <= year):
                    continue
                works[qid][code] = (year, en, zh)

        # Refuse conflicting Wikidata claims in either direction. An IMDb ID,
        # typed TMDB ID or platform ID may only designate one title per index.
        counts = Counter(val for claims in works.values() for code in claims for val in code if val)
        ranked = []
        for qid, claims in works.items():
            if len(claims) != 1:
                continue
            code, (year, en, zh) = next(iter(claims.items()))
            if any(counts[v] > 1 for v in code if v):
                continue
            rank = ((qid, network) in broadcasts, int(stats.get(qid, {}).get("links", 0)), year)
            ranked.append((rank, "\t".join((*code, str(year), en, zh))))
        if len(ranked) < {"netflix": 20000, "apple-tv": 100, "disney-plus": 1800}[platform]:
            raise ValueError(f"unexpectedly short index for {platform}")
        print(platform, len(ranked))
        lines = [line.rsplit("\t", 1) for _, line in sorted(ranked, reverse=True)]
        # Many zh labels are Traditional. Normalize just the Chinese column for zh-Hans search.
        translated = subprocess.check_output(["uconv", "-x", "Traditional-Simplified"],
                                             input="".join(zh + "\n" for _, zh in lines).encode())
        labels = translated.decode().splitlines()
        if len(labels) != len(lines):
            raise ValueError("invalid title conversion")
        data = "".join(row + "\t" + zh + "\n" for (row, _), zh in zip(lines, labels))
        yield platform, gzip.compress(data.encode(), compresslevel=9, mtime=0)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--from-json", type=Path, help="directory with saved WDQS JSON responses")
    indexes = dict(build(parser.parse_args().from_json))
    OUTPUT.mkdir(exist_ok=True)
    for name, data in indexes.items():
        (OUTPUT / (name + ".tsv.gz")).write_bytes(data)
