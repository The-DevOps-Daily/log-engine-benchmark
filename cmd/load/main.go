// load sends the dataset to one engine through its native bulk API with the
// same batch size and worker count for every engine, and writes a summary.
package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/golang/snappy"
)

type batch struct{ lines [][]byte }

func field(line []byte, key string) []byte {
	k := []byte(`"` + key + `":"`)
	i := bytes.Index(line, k)
	if i < 0 {
		return nil
	}
	rest := line[i+len(k):]
	j := bytes.IndexByte(rest, '"')
	return rest[:j]
}

func tag(b []byte, f int, wt int) []byte { return binary.AppendUvarint(b, uint64(f<<3|wt)) }

func lenField(b []byte, f int, v []byte) []byte {
	b = tag(b, f, 2)
	b = binary.AppendUvarint(b, uint64(len(v)))
	return append(b, v...)
}

// lokiBody encodes a logproto.PushRequest by hand and snappy-compresses it,
// which is the wire format Promtail and Alloy use.
func lokiBody(lines [][]byte) []byte {
	streams := map[string][]byte{}
	order := []string{}
	for _, l := range lines {
		ts, err := time.Parse("2006-01-02T15:04:05.000Z", string(field(l, "@timestamp")))
		if err != nil {
			log.Fatalf("bad timestamp in %s", l)
		}
		labels := fmt.Sprintf(`{app="%s", env="prod", instance="%s", kind="%s"}`,
			field(l, "app"), field(l, "instance"), field(l, "kind"))
		var tsb []byte
		tsb = tag(tsb, 1, 0)
		tsb = binary.AppendUvarint(tsb, uint64(ts.Unix()))
		if n := ts.Nanosecond(); n != 0 {
			tsb = tag(tsb, 2, 0)
			tsb = binary.AppendUvarint(tsb, uint64(n))
		}
		var e []byte
		e = lenField(e, 1, tsb)
		e = lenField(e, 2, l)
		if _, ok := streams[labels]; !ok {
			order = append(order, labels)
		}
		streams[labels] = lenField(streams[labels], 2, e)
	}
	var req []byte
	for _, labels := range order {
		s := lenField(nil, 1, []byte(labels))
		s = append(s, streams[labels]...)
		req = lenField(req, 1, s)
	}
	return snappy.Encode(nil, req)
}

func main() {
	engine := flag.String("engine", "", "es | loki | oo")
	base := flag.String("url", "", "engine base URL, e.g. http://10.135.0.5:9200")
	file := flag.String("file", "dataset.ndjson", "dataset")
	expected := flag.String("expected", "expected.json", "expected.json from gen (for the stamp)")
	batchSize := flag.Int("batch", 10000, "lines per request")
	workers := flag.Int("workers", 8, "concurrent requests")
	out := flag.String("out", "ingest.json", "summary output")
	flag.Parse()

	var exp struct {
		Sha string `json:"dataset_sha256"`
	}
	eb, err := os.ReadFile(*expected)
	if err != nil {
		log.Fatal(err)
	}
	json.Unmarshal(eb, &exp)

	var endpoint, ctype string
	switch *engine {
	case "es":
		endpoint, ctype = *base+"/logs-nginx-default/_bulk?filter_path=errors,items.*.error", "application/x-ndjson"
	case "loki":
		endpoint, ctype = *base+"/loki/api/v1/push", "application/x-protobuf"
	case "oo":
		endpoint, ctype = *base+"/api/default/nginx/_json", "application/json"
	default:
		log.Fatal("-engine must be es, loki or oo")
	}
	user, pass := os.Getenv("OO_USER"), os.Getenv("OO_PASS")

	client := &http.Client{
		Timeout:   5 * time.Minute,
		Transport: &http.Transport{MaxIdleConnsPerHost: *workers, DisableCompression: true},
	}

	f, err := os.Open(*file)
	if err != nil {
		log.Fatal(err)
	}
	ch := make(chan batch, *workers*2)
	var sentLines, sentBytes, retries, failedDocs, batches int64
	var mu sync.Mutex
	lat := []float64{}

	var wg sync.WaitGroup
	for i := 0; i < *workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range ch {
				var body []byte
				switch *engine {
				case "es":
					var buf bytes.Buffer
					for _, l := range b.lines {
						buf.WriteString("{\"create\":{}}\n")
						buf.Write(l)
						buf.WriteByte('\n')
					}
					body = buf.Bytes()
				case "loki":
					body = lokiBody(b.lines)
				case "oo":
					body = append([]byte{'['}, bytes.Join(b.lines, []byte{','})...)
					body = append(body, ']')
				}
				for attempt := 0; ; attempt++ {
					req, _ := http.NewRequest("POST", endpoint, bytes.NewReader(body))
					req.Header.Set("Content-Type", ctype)
					if *engine == "oo" {
						req.SetBasicAuth(user, pass)
					}
					t0 := time.Now()
					resp, err := client.Do(req)
					var rb []byte
					code := 0
					if err == nil {
						rb, _ = io.ReadAll(resp.Body)
						resp.Body.Close()
						code = resp.StatusCode
					}
					ms := float64(time.Since(t0).Microseconds()) / 1000
					if err != nil || code == 429 || code >= 500 {
						if attempt >= 30 {
							log.Fatalf("giving up after %d attempts: %v %d %s", attempt, err, code, rb)
						}
						atomic.AddInt64(&retries, 1)
						time.Sleep(time.Duration(min(5000, 200<<min(attempt, 5))) * time.Millisecond)
						continue
					}
					if code >= 300 {
						log.Fatalf("HTTP %d: %s", code, rb)
					}
					switch *engine {
					case "es":
						if !bytes.Contains(rb, []byte(`"errors":false`)) {
							var r struct {
								Items []map[string]any `json:"items"`
							}
							json.Unmarshal(rb, &r)
							atomic.AddInt64(&failedDocs, int64(len(r.Items)))
							log.Printf("bulk errors: %.300s", rb)
						}
					case "oo":
						var r struct {
							Status []struct {
								Failed int64 `json:"failed"`
							} `json:"status"`
						}
						json.Unmarshal(rb, &r)
						for _, s := range r.Status {
							atomic.AddInt64(&failedDocs, s.Failed)
						}
					}
					mu.Lock()
					lat = append(lat, ms)
					mu.Unlock()
					break
				}
				n := int64(0)
				for _, l := range b.lines {
					n += int64(len(l) + 1)
				}
				atomic.AddInt64(&sentLines, int64(len(b.lines)))
				atomic.AddInt64(&sentBytes, n)
				atomic.AddInt64(&batches, 1)
			}
		}()
	}

	start := time.Now()
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				n := atomic.LoadInt64(&sentLines)
				log.Printf("%d lines, %.0f lines/s, retries %d", n, float64(n)/time.Since(start).Seconds(), atomic.LoadInt64(&retries))
			}
		}
	}()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	cur := batch{}
	for sc.Scan() {
		l := append([]byte(nil), sc.Bytes()...)
		cur.lines = append(cur.lines, l)
		if len(cur.lines) == *batchSize {
			ch <- cur
			cur = batch{}
		}
	}
	if err := sc.Err(); err != nil {
		log.Fatal(err)
	}
	if len(cur.lines) > 0 {
		ch <- cur
	}
	close(ch)
	wg.Wait()
	close(done)
	secs := time.Since(start).Seconds()

	sort.Float64s(lat)
	pct := func(p float64) float64 { return lat[int(p*float64(len(lat)-1)+0.5)] }
	sum := map[string]any{
		"engine":         *engine,
		"lines":          sentLines,
		"raw_bytes":      sentBytes,
		"batches":        batches,
		"batch_lines":    *batchSize,
		"workers":        *workers,
		"seconds":        secs,
		"lines_per_sec":  float64(sentLines) / secs,
		"raw_mb_per_sec": float64(sentBytes) / secs / 1e6,
		"retries":        retries,
		"failed_docs":    failedDocs,
		"batch_ms_p50":   pct(0.5),
		"batch_ms_p95":   pct(0.95),
		"batch_ms_max":   lat[len(lat)-1],
		"started_unix":   start.Unix(),
		"finished_unix":  time.Now().Unix(),
		"dataset_sha256": exp.Sha,
		"code_stamp":     os.Getenv("CODE_STAMP"),
	}
	ob, _ := json.MarshalIndent(sum, "", "  ")
	os.WriteFile(*out, append(ob, '\n'), 0o644)
	fmt.Println(string(ob))
	if failedDocs > 0 {
		log.Fatalf("%d documents failed", failedDocs)
	}
}
