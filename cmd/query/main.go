// query runs the fixed query set against one engine, warm or cold, checks
// every answer against expected.json and writes one CSV row per run.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/The-DevOps-Daily/log-engine-benchmark/internal/rng"
)

type Query struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Shape string          `json:"shape"`
	ES    json.RawMessage `json:"es"`
	Loki  json.RawMessage `json:"loki"`
	OO    json.RawMessage `json:"oo"`
}

type kv struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
}

type result struct {
	count    int64
	groups   []kv
	docsTs   []int64 // ms
	engineMs float64
	cacheTag string
}

var (
	engine, base string
	client       = &http.Client{Timeout: 10 * time.Minute}
	ooUser       = os.Getenv("OO_USER")
	ooPass       = os.Getenv("OO_PASS")
)

func num(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return int64(f)
	case json.Number:
		f, _ := x.Float64()
		return int64(f)
	}
	return -1
}

func keyStr(v any) string {
	switch x := v.(type) {
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case string:
		return x
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

func toMs(s string) int64 {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return -1
	}
	return t.UnixMilli()
}

func do(req *http.Request) ([]byte, int, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return b, resp.StatusCode, err
}

func run(raw []byte) (result, []byte, int, error) {
	var res result
	switch engine {
	case "es":
		var spec struct {
			Body json.RawMessage `json:"body"`
		}
		json.Unmarshal(raw, &spec)
		req, _ := http.NewRequest("POST", base+"/logs-nginx-default/_search?request_cache=false", bytes.NewReader(spec.Body))
		req.Header.Set("Content-Type", "application/json")
		b, code, err := do(req)
		if err != nil || code != 200 {
			return res, b, code, err
		}
		var r struct {
			Took float64 `json:"took"`
			Hits struct {
				Total struct {
					Value int64 `json:"value"`
				} `json:"total"`
				Hits []struct {
					Source map[string]any `json:"_source"`
				} `json:"hits"`
			} `json:"hits"`
			Aggs struct {
				G struct {
					Buckets []struct {
						Key      any   `json:"key"`
						DocCount int64 `json:"doc_count"`
					} `json:"buckets"`
				} `json:"g"`
			} `json:"aggregations"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return res, b, code, err
		}
		res.engineMs = r.Took
		res.count = r.Hits.Total.Value
		for _, bk := range r.Aggs.G.Buckets {
			res.groups = append(res.groups, kv{keyStr(bk.Key), bk.DocCount})
		}
		for _, h := range r.Hits.Hits {
			res.docsTs = append(res.docsTs, toMs(fmt.Sprint(h.Source["@timestamp"])))
		}
		return res, b, code, nil

	case "loki":
		var spec struct {
			Type, Time, Start, End, Direction, Query string
			Limit                                    int
		}
		json.Unmarshal(raw, &spec)
		v := url.Values{"query": {spec.Query}}
		path := "/loki/api/v1/query"
		if spec.Type == "range" {
			path = "/loki/api/v1/query_range"
			v.Set("start", spec.Start)
			v.Set("end", spec.End)
			v.Set("limit", strconv.Itoa(spec.Limit))
			v.Set("direction", spec.Direction)
		} else {
			v.Set("time", spec.Time)
		}
		req, _ := http.NewRequest("GET", base+path+"?"+v.Encode(), nil)
		b, code, err := do(req)
		if err != nil || code != 200 {
			return res, b, code, err
		}
		var r struct {
			Data struct {
				ResultType string `json:"resultType"`
				Result     []struct {
					Metric map[string]string `json:"metric"`
					Value  []any             `json:"value"`
					Values [][]string        `json:"values"`
				} `json:"result"`
				Stats struct {
					Summary struct {
						ExecTime float64 `json:"execTime"`
					} `json:"summary"`
				} `json:"stats"`
			} `json:"data"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return res, b, code, err
		}
		res.engineMs = r.Data.Stats.Summary.ExecTime * 1000
		for _, s := range r.Data.Result {
			if r.Data.ResultType == "streams" {
				for _, e := range s.Values {
					ns, _ := strconv.ParseInt(e[0], 10, 64)
					res.docsTs = append(res.docsTs, ns/1e6)
				}
				continue
			}
			c := num(s.Value[1])
			res.count += c
			key := ""
			for _, lv := range s.Metric {
				key = lv
			}
			res.groups = append(res.groups, kv{key, c})
		}
		return res, b, code, nil

	case "oo":
		var spec struct {
			Start, End, SQL string
			Size            int
		}
		json.Unmarshal(raw, &spec)
		st, _ := time.Parse(time.RFC3339, spec.Start)
		en, _ := time.Parse(time.RFC3339, spec.End)
		body, _ := json.Marshal(map[string]any{"query": map[string]any{
			"sql": spec.SQL, "start_time": st.UnixMicro(), "end_time": en.UnixMicro(), "from": 0, "size": spec.Size,
		}})
		req, _ := http.NewRequest("POST", base+"/api/default/_search?type=logs&use_cache=false", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.SetBasicAuth(ooUser, ooPass)
		b, code, err := do(req)
		if err != nil || code != 200 {
			return res, b, code, err
		}
		var r struct {
			Took             float64          `json:"took"`
			Hits             []map[string]any `json:"hits"`
			ResultCacheRatio float64          `json:"result_cache_ratio"`
			CachedRatio      float64          `json:"cached_ratio"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return res, b, code, err
		}
		res.engineMs = r.Took
		res.cacheTag = fmt.Sprintf("result_cache_ratio=%g cached_ratio=%g", r.ResultCacheRatio, r.CachedRatio)
		for _, h := range r.Hits {
			if c, ok := h["c"]; ok {
				res.count = num(c)
				if k, ok := h["k"]; ok {
					res.groups = append(res.groups, kv{keyStr(k), num(c)})
				}
				continue
			}
			if ts, ok := h["_timestamp"]; ok {
				res.docsTs = append(res.docsTs, num(ts)/1000)
			}
		}
		return res, b, code, nil
	}
	return res, nil, 0, fmt.Errorf("unknown engine")
}

// check compares a result with the generator's answer and says why it differs.
func check(q Query, res result, want json.RawMessage) (bool, string) {
	switch q.Shape {
	case "count":
		var w struct{ Count int64 }
		json.Unmarshal(want, &w)
		return res.count == w.Count, fmt.Sprintf("got=%d want=%d", res.count, w.Count)
	case "groups":
		var w []kv
		json.Unmarshal(want, &w)
		g := append([]kv(nil), res.groups...)
		sort.Slice(g, func(i, j int) bool {
			if g[i].Count != g[j].Count {
				return g[i].Count > g[j].Count
			}
			return g[i].Key < g[j].Key
		})
		if len(g) != len(w) {
			return false, fmt.Sprintf("got %d groups want %d", len(g), len(w))
		}
		for i := range w {
			if g[i] != w[i] {
				return false, fmt.Sprintf("group %d got=%v want=%v", i, g[i], w[i])
			}
		}
		return true, fmt.Sprintf("top=%s:%d", g[0].Key, g[0].Count)
	case "docs":
		var w struct {
			Count    int64 `json:"count"`
			NewestMs int64 `json:"newest_ms"`
			OldestMs int64 `json:"oldest_ms"`
		}
		json.Unmarshal(want, &w)
		n := int64(len(res.docsTs))
		if n != w.Count {
			return false, fmt.Sprintf("got %d docs want %d", n, w.Count)
		}
		if w.NewestMs != 0 {
			ts := append([]int64(nil), res.docsTs...)
			sort.Slice(ts, func(i, j int) bool { return ts[i] < ts[j] })
			if ts[len(ts)-1] != w.NewestMs || ts[0] != w.OldestMs {
				return false, fmt.Sprintf("newest/oldest got %d/%d want %d/%d", ts[len(ts)-1], ts[0], w.NewestMs, w.OldestMs)
			}
		}
		return true, fmt.Sprintf("docs=%d", n)
	}
	return false, "unknown shape"
}

func main() {
	flag.StringVar(&engine, "engine", "", "es | loki | oo")
	flag.StringVar(&base, "url", "", "engine base URL")
	qpath := flag.String("queries", "queries.json", "query set")
	epath := flag.String("expected", "expected.json", "expected answers from gen")
	phase := flag.String("phase", "warm", "warm | cold")
	rounds := flag.Int("rounds", 30, "timed rounds")
	warmup := flag.Int("warmup", 2, "untimed warm-up passes (warm phase)")
	reset := flag.String("reset", "", "shell command that restarts the engine and drops the page cache (cold phase)")
	out := flag.String("out", "", "CSV output (must not exist)")
	only := flag.String("only", "", "comma-separated query ids (default all)")
	flag.Parse()

	var qs []Query
	qb, err := os.ReadFile(*qpath)
	if err != nil {
		log.Fatal(err)
	}
	var exp struct {
		WindowStart string                     `json:"window_start"`
		WindowEnd   string                     `json:"window_end"`
		Sha         string                     `json:"dataset_sha256"`
		Params      map[string]string          `json:"params"`
		Answers     map[string]json.RawMessage `json:"answers"`
	}
	eb, err := os.ReadFile(*epath)
	if err != nil {
		log.Fatal(err)
	}
	json.Unmarshal(eb, &exp)
	s := string(qb)
	for k, v := range map[string]string{
		"{{START}}": exp.WindowStart, "{{END}}": exp.WindowEnd,
		"{{HOUR_START}}": exp.Params["hour_start"], "{{HOUR_END}}": exp.Params["hour_end"],
		"{{TAIL_START}}": exp.Params["tail_start"], "{{REQUEST_ID}}": exp.Params["request_id"],
	} {
		s = strings.ReplaceAll(s, k, v)
	}
	if err := json.Unmarshal([]byte(s), &qs); err != nil {
		log.Fatal(err)
	}
	if *only != "" {
		keep := map[string]bool{}
		for _, id := range strings.Split(*only, ",") {
			keep[id] = true
		}
		var f []Query
		for _, q := range qs {
			if keep[q.ID] {
				f = append(f, q)
			}
		}
		qs = f
	}
	if *phase == "cold" && *reset == "" {
		log.Fatal("cold phase needs -reset")
	}

	// One writer per file: refuse to append to an existing run.
	f, err := os.OpenFile(*out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		log.Fatalf("open %s: %v", *out, err)
	}
	defer f.Close()
	fmt.Fprintf(f, "# engine=%s phase=%s dataset_sha256=%s code_stamp=%s started=%s\n",
		engine, *phase, exp.Sha, os.Getenv("CODE_STAMP"), time.Now().UTC().Format(time.RFC3339))
	fmt.Fprintln(f, "engine,phase,round,query,ms,engine_ms,ok,http,reset_ms,detail")

	spec := func(q Query) json.RawMessage {
		switch engine {
		case "es":
			return q.ES
		case "loki":
			return q.Loki
		}
		return q.OO
	}
	one := func(ph string, round int, q Query, resetMs float64) {
		t0 := time.Now()
		res, body, code, err := run(spec(q))
		ms := float64(time.Since(t0).Microseconds()) / 1000
		ok, detail := false, ""
		if err != nil || code != 200 {
			detail = fmt.Sprintf("error %v %.200s", err, body)
		} else {
			ok, detail = check(q, res, exp.Answers[q.ID])
			if res.cacheTag != "" {
				detail += " " + res.cacheTag
			}
		}
		detail = strings.NewReplacer(",", ";", "\n", " ", "\"", "'").Replace(detail)
		fmt.Fprintf(f, "%s,%s,%d,%s,%.2f,%.2f,%t,%d,%.0f,%s\n", engine, ph, round, q.ID, ms, res.engineMs, ok, code, resetMs, detail)
		log.Printf("%s %s r%d %s %.1f ms ok=%t %s", engine, ph, round, q.ID, ms, ok, detail)
	}
	h := fnv.New32a()
	h.Write([]byte(engine + *phase))
	r := rng.New(h.Sum32())
	order := func() []Query {
		o := append([]Query(nil), qs...)
		for i := len(o) - 1; i > 0; i-- { // Fisher-Yates with the seeded generator
			j := r.Intn(i + 1)
			o[i], o[j] = o[j], o[i]
		}
		return o
	}

	if *phase == "warm" {
		for w := 0; w < *warmup; w++ {
			for _, q := range order() {
				one("warmup", w, q, math.NaN())
			}
		}
	}
	for round := 0; round < *rounds; round++ {
		for _, q := range order() {
			resetMs := math.NaN()
			if *phase == "cold" {
				t0 := time.Now()
				cmd := exec.Command("bash", "-c", *reset)
				cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
				if err := cmd.Run(); err != nil {
					log.Fatalf("reset failed: %v", err)
				}
				resetMs = float64(time.Since(t0).Milliseconds())
			}
			one(*phase, round, q, resetMs)
		}
	}
}
