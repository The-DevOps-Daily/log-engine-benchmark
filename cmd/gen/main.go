// gen writes a seeded synthetic nginx + app log dataset (NDJSON) and the
// expected answer to every benchmark query, computed while writing.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/The-DevOps-Daily/log-engine-benchmark/internal/rng"
)

var (
	apps      = []string{"shop", "api", "checkout", "auth"}
	appW      = rng.Cumulative([]float64{40, 30, 20, 10})
	instances = []string{"web-01", "web-02", "web-03", "web-04", "web-05", "web-06"}
	statuses  = []int{200, 201, 204, 301, 304, 400, 401, 403, 404, 429, 499, 500, 502, 503, 504}
	statusW   = rng.Cumulative([]float64{78, 3, 2, 1.5, 4, 2, 1.5, 0.8, 4, 0.7, 0.5, 0.8, 0.5, 0.5, 0.2})
	methods   = []string{"GET", "POST", "PUT", "DELETE"}
	methodW   = rng.Cumulative([]float64{85, 10, 3, 2})
	referers  = []string{"-", "https://shop.example.com/", "https://www.google.com/", "https://shop.example.com/products"}
	refererW  = rng.Cumulative([]float64{50, 30, 15, 5})
	agents    = []string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
		"Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0",
		"Mozilla/5.0 (iPad; CPU OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
		"Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)",
		"kube-probe/1.31",
		"Prometheus/2.53.0",
		"curl/8.5.0",
		"python-requests/2.32.3",
		"Go-http-client/1.1",
		"okhttp/4.12.0",
	}
	agentW = rng.Cumulative([]float64{30, 14, 16, 10, 4, 5, 3, 3, 1.5, 5, 2, 2, 2, 1.5, 1})
	levels = []string{"info", "warn", "error"}
	levelW = rng.Cumulative([]float64{70, 20, 10})
	tables = []string{"orders", "carts", "users", "payments", "inventory"}
	deps   = []string{"payments", "inventory", "search", "recommendations"}
	jobs   = []string{"reindex-products", "send-receipts", "expire-carts", "sync-stock"}
	codes  = []string{"card_declined", "insufficient_funds", "expired_card", "do_not_honor"}

	userOrders = regexp.MustCompile(`^/api/v[12]/users/[0-9]+/orders$`)
)

// buildPaths returns ~330 distinct URIs with Zipf weights. The /users/N/orders
// family gets a fixed 5% share so the regex query has a known, sizeable answer.
func buildPaths(r *rng.Rand) ([]string, []float64) {
	base := []string{"/", "/products", "/cart", "/checkout", "/login", "/logout", "/search", "/account",
		"/api/v1/products", "/api/v1/cart", "/api/v1/cart/items", "/api/v1/orders", "/api/v1/auth/login",
		"/api/v1/auth/refresh", "/api/v1/search", "/api/v1/recommendations", "/api/v1/inventory",
		"/api/v1/payments", "/api/v1/payments/webhook", "/api/v1/shipping/rates", "/api/v2/products",
		"/api/v2/search", "/api/v2/cart", "/healthz", "/readyz", "/metrics", "/favicon.ico", "/robots.txt",
		"/sitemap.xml", "/api/v1/users/me", "/api/v1/users/me/addresses", "/api/v1/coupons/validate",
		"/api/v1/reviews", "/api/v1/wishlist", "/api/v1/categories", "/api/v1/banners", "/api/v1/config",
		"/api/v1/events", "/api/v1/newsletter", "/api/v1/contact", "/about", "/help", "/terms", "/privacy",
		"/api/v1/stores", "/api/v1/gift-cards", "/api/v1/returns", "/api/v1/tracking", "/api/v1/locale",
		"/api/v1/currency", "/api/v1/feature-flags", "/api/v1/session", "/api/v1/notifications",
		"/api/v1/loyalty", "/api/v1/referrals", "/api/v1/subscriptions", "/api/v1/invoices",
		"/api/v1/exports", "/api/v1/imports", "/api/v1/webhooks"}
	for i := 0; i < 30; i++ {
		base = append(base, fmt.Sprintf("/products/item-%03d", i+1))
	}
	for _, ext := range []string{"js", "css"} {
		for i := 0; i < 20; i++ {
			base = append(base, fmt.Sprintf("/static/%s/chunk-%08x.%s", ext, r.Uint32(), ext))
		}
	}
	paths := []string{}
	w := []float64{}
	total := 0.0
	for i := range base {
		total += 1 / math.Pow(float64(i+1), 1.1)
	}
	for i, p := range base {
		paths = append(paths, p)
		w = append(w, 0.95*(1/math.Pow(float64(i+1), 1.1))/total)
	}
	for _, v := range []string{"v1", "v2"} {
		for u := 1; u <= 100; u++ {
			paths = append(paths, fmt.Sprintf("/api/%s/users/%d/orders", v, u))
			w = append(w, 0.05/200)
		}
	}
	return paths, w
}

// perSecond spreads n lines over 86400 seconds with a daily curve that peaks at 15:00 UTC.
func perSecond(n int) []int {
	w := make([]float64, 86400)
	sum := 0.0
	for s := range w {
		w[s] = 1 + 0.6*math.Sin(2*math.Pi*(float64(s)/86400-0.375))
		sum += w[s]
	}
	counts := make([]int, 86400)
	type rem struct {
		s int
		f float64
	}
	rems := make([]rem, 86400)
	got := 0
	for s := range w {
		exact := float64(n) * w[s] / sum
		counts[s] = int(exact)
		got += counts[s]
		rems[s] = rem{s, exact - float64(counts[s])}
	}
	sort.Slice(rems, func(i, j int) bool {
		if rems[i].f != rems[j].f {
			return rems[i].f > rems[j].f
		}
		return rems[i].s < rems[j].s
	})
	for i := 0; i < n-got; i++ {
		counts[rems[i].s]++
	}
	return counts
}

type kv struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

func topN(m map[string]int, n int) []kv {
	out := []kv{}
	for k, v := range m {
		out = append(out, kv{k, v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func main() {
	lines := flag.Int("lines", 30_000_000, "number of log lines")
	seed := flag.Uint("seed", 20261222, "PRNG seed")
	endStr := flag.String("end", "2026-12-18T00:00:00Z", "end of the 24 h window (exclusive)")
	outPath := flag.String("out", "dataset.ndjson", "dataset output")
	expPath := flag.String("expected", "expected.json", "expected answers output")
	flag.Parse()

	end, err := time.Parse(time.RFC3339, *endStr)
	if err != nil {
		log.Fatal(err)
	}
	start := end.Add(-24 * time.Hour)
	r := rng.New(uint32(*seed))
	paths, pathW := buildPaths(r)
	pathCum := rng.Cumulative(pathW)
	ips := make([]string, 50000)
	for i := range ips {
		ips[i] = fmt.Sprintf("%d.%d.%d.%d", 1+r.Intn(222), r.Intn(256), r.Intn(256), 1+r.Intn(254))
	}

	f, err := os.Create(*outPath)
	if err != nil {
		log.Fatal(err)
	}
	h := sha256.New()
	w := bufio.NewWriterSize(io.MultiWriter(f, h), 8<<20)

	counts := perSecond(*lines)
	var (
		total, bytes, access, appLines                int
		status502, timeoutTok, timeoutLine, hourCount int
		regexCount, needleCount, needleSubstr         int
		byStatus                                      = map[string]int{}
		byPath                                        = map[string]int{}
		lastReq                                       = make([]string, len(apps))
		lastUser                                      = make([]string, len(apps))
		needle                                        string
		needleAt                                      = int(0.6 * float64(*lines))
		tail                                          []int64 // newest checkout timestamps (ms)
		hourFrom                                      = start.Add(14 * time.Hour).UnixMilli()
		hourTo                                        = start.Add(15 * time.Hour).UnixMilli()
	)
	buf := make([]byte, 0, 1024)
	offs := make([]int, 0, 2048)
	hexid := func() string {
		return fmt.Sprintf("%08x%08x%08x%08x", r.Uint32(), r.Uint32(), r.Uint32(), r.Uint32())
	}

	for s := 0; s < 86400; s++ {
		offs = offs[:0]
		for i := 0; i < counts[s]; i++ {
			offs = append(offs, 1+r.Intn(999)) // never on a whole second, so no line sits on a query boundary
		}
		sort.Ints(offs)
		for _, ms := range offs {
			tsMs := start.UnixMilli() + int64(s)*1000 + int64(ms)
			ts := time.UnixMilli(tsMs).UTC().Format("2006-01-02T15:04:05.000Z")
			a := r.Weighted(appW)
			inst := instances[r.Intn(len(instances))]
			buf = buf[:0]
			buf = append(buf, `{"@timestamp":"`...)
			buf = append(buf, ts...)
			buf = append(buf, `","app":"`...)
			buf = append(buf, apps[a]...)
			buf = append(buf, `","instance":"`...)
			buf = append(buf, inst...)
			var reqID, uri, msg string
			st := 0
			isAccess := r.Float() < 0.85
			if isAccess {
				access++
				st = statuses[r.Weighted(statusW)]
				uri = paths[r.Weighted(pathCum)]
				reqID = hexid()
				user := "u-" + strconv.Itoa(1+int(math.Pow(r.Float(), 3)*500000))
				lastReq[a], lastUser[a] = reqID, user
				bodyBytes := 0
				if st != 204 && st != 304 {
					bodyBytes = 200 + int(math.Pow(r.Float(), 3)*50000)
				}
				rt := 0.001 + math.Pow(r.Float(), 4)*2.5
				if st == 504 {
					rt = 60
				}
				buf = append(buf, `","kind":"access","remote_addr":"`...)
				buf = append(buf, ips[int(math.Pow(r.Float(), 2)*float64(len(ips)))]...)
				buf = append(buf, `","request_method":"`...)
				buf = append(buf, methods[r.Weighted(methodW)]...)
				buf = append(buf, `","uri":"`...)
				buf = append(buf, uri...)
				buf = append(buf, `","status":`...)
				buf = strconv.AppendInt(buf, int64(st), 10)
				buf = append(buf, `,"body_bytes_sent":`...)
				buf = strconv.AppendInt(buf, int64(bodyBytes), 10)
				buf = append(buf, `,"request_time":`...)
				buf = strconv.AppendFloat(buf, math.Round(rt*1000)/1000, 'f', 3, 64)
				buf = append(buf, `,"http_referer":"`...)
				buf = append(buf, referers[r.Weighted(refererW)]...)
				buf = append(buf, `","http_user_agent":"`...)
				buf = append(buf, agents[r.Weighted(agentW)]...)
				buf = append(buf, `","request_id":"`...)
				buf = append(buf, reqID...)
				buf = append(buf, `","user_id":"`...)
				buf = append(buf, user...)
				buf = append(buf, `"}`...)
			} else {
				appLines++
				lvl := levels[r.Weighted(levelW)]
				if lastReq[a] != "" && r.Float() < 0.8 {
					reqID = lastReq[a]
				} else {
					reqID = hexid()
				}
				user := lastUser[a]
				if user == "" {
					user = "u-1"
				}
				oid := 100000 + r.Intn(900000)
				dur := 50 + r.Intn(5000)
				switch lvl {
				case "info":
					switch r.Intn(4) {
					case 0:
						msg = fmt.Sprintf("order %d placed total=%d.%02d items=%d", oid, 5+r.Intn(500), r.Intn(100), 1+r.Intn(9))
					case 1:
						msg = fmt.Sprintf("cache hit ratio %.2f for %s", r.Float(), tables[r.Intn(len(tables))])
					case 2:
						msg = fmt.Sprintf("user %s logged in from %s", user, ips[r.Intn(len(ips))])
					default:
						msg = fmt.Sprintf("job %s finished in %d ms", jobs[r.Intn(len(jobs))], dur)
					}
				case "warn":
					switch r.Intn(3) {
					case 0:
						msg = fmt.Sprintf("slow query on %s took %d ms", tables[r.Intn(len(tables))], dur)
					case 1:
						msg = fmt.Sprintf("retrying payment for order %d attempt %d", oid, 2+r.Intn(3))
					default:
						msg = fmt.Sprintf("rate limit near for client %s", ips[r.Intn(len(ips))])
					}
				default:
					switch r.Intn(4) {
					case 0:
						msg = fmt.Sprintf("upstream timeout calling %s after %d ms", deps[r.Intn(len(deps))], dur)
					case 1:
						msg = fmt.Sprintf("db query timeout on %s after %d ms", tables[r.Intn(len(tables))], dur)
					case 2:
						msg = fmt.Sprintf("payment declined for order %d code %s", oid, codes[r.Intn(len(codes))])
					default:
						msg = fmt.Sprintf("connection reset by peer while reading from %s", deps[r.Intn(len(deps))])
					}
				}
				buf = append(buf, `","kind":"app","level":"`...)
				buf = append(buf, lvl...)
				buf = append(buf, `","message":"`...)
				buf = append(buf, msg...)
				buf = append(buf, `","request_id":"`...)
				buf = append(buf, reqID...)
				buf = append(buf, `","user_id":"`...)
				buf = append(buf, user...)
				buf = append(buf, `"}`...)
			}

			// ground truth
			line := string(buf)
			if isAccess {
				byStatus[strconv.Itoa(st)]++
				byPath[uri]++
				if st == 502 {
					status502++
				}
				if userOrders.MatchString(uri) {
					regexCount++
				}
			}
			for _, tok := range strings.Fields(msg) {
				if tok == "timeout" {
					timeoutTok++
					break
				}
			}
			if strings.Contains(line, "timeout") {
				timeoutLine++
			}
			if tsMs >= hourFrom && tsMs < hourTo {
				hourCount++
			}
			if needle == "" && isAccess && total >= needleAt {
				needle = reqID
			}
			if needle != "" {
				if reqID == needle {
					needleCount++
				}
				if strings.Contains(line, needle) {
					needleSubstr++
				}
			}
			if apps[a] == "checkout" {
				tail = append(tail, tsMs)
				if len(tail) > 1000 {
					tail = tail[len(tail)-100:]
				}
			}
			buf = append(buf, '\n')
			w.Write(buf)
			total++
			bytes += len(buf)
		}
	}
	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	f.Close()
	if timeoutTok != timeoutLine {
		log.Fatalf("token count %d != substring count %d: full-text answers would differ by engine", timeoutTok, timeoutLine)
	}
	if needleCount != needleSubstr {
		log.Fatalf("needle appears outside request_id")
	}
	tail = tail[len(tail)-100:]

	exp := map[string]any{
		"generator":      "cmd/gen v1",
		"seed":           *seed,
		"window_start":   start.Format(time.RFC3339),
		"window_end":     end.Format(time.RFC3339),
		"lines":          total,
		"access_lines":   access,
		"app_lines":      appLines,
		"raw_bytes":      bytes,
		"dataset_sha256": hex.EncodeToString(h.Sum(nil)),
		"distinct_uris":  len(byPath),
		"params": map[string]any{
			"request_id": needle,
			"hour_start": start.Add(14 * time.Hour).Format(time.RFC3339),
			"hour_end":   start.Add(15 * time.Hour).Format(time.RFC3339),
			"tail_start": end.Add(-15 * time.Minute).Format(time.RFC3339),
		},
		"answers": map[string]any{
			"q1_status_502":    map[string]int{"count": status502},
			"q2_fulltext":      map[string]int{"count": timeoutTok},
			"q3_hour_count":    map[string]int{"count": hourCount},
			"q4_top_status":    topN(byStatus, 10),
			"q5_top_uris":      topN(byPath, 10),
			"q6_regex":         map[string]int{"count": regexCount},
			"q7_request_id":    map[string]int{"count": needleCount},
			"q8_checkout_tail": map[string]any{"count": 100, "newest_ms": tail[99], "oldest_ms": tail[0]},
		},
	}
	out, _ := json.MarshalIndent(exp, "", "  ")
	if err := os.WriteFile(*expPath, append(out, '\n'), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Fprintf(os.Stderr, "wrote %d lines, %d bytes, %d distinct uris\n", total, bytes, len(byPath))
}
