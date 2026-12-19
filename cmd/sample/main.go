// sample writes CPU and memory of one cgroup (the engine container) plus host
// steal time, once per second, until it is stopped.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func kvFile(path string) map[string]int64 {
	m := map[string]int64{}
	f, err := os.Open(path)
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Fields(sc.Text())
		if len(p) >= 2 {
			v, _ := strconv.ParseInt(p[1], 10, 64)
			m[strings.TrimSuffix(p[0], ":")] = v
		}
	}
	return m
}

// hostCPU returns total and steal jiffies from /proc/stat.
func hostCPU() (total, steal, idle int64) {
	b, _ := os.ReadFile("/proc/stat")
	line := strings.SplitN(string(b), "\n", 2)[0]
	for i, v := range strings.Fields(line)[1:] {
		n, _ := strconv.ParseInt(v, 10, 64)
		total += n
		if i == 3 || i == 4 {
			idle += n
		}
		if i == 7 {
			steal = n
		}
	}
	return
}

func main() {
	cg := flag.String("cgroup", "", "cgroup v2 dir of the container; empty = whole host")
	out := flag.String("out", "samples.csv", "CSV output")
	flag.Parse()

	f, err := os.Create(*out)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	fmt.Fprintln(f, "unix_ms,cpu_cores,anon_mb,file_mb,host_avail_mb,steal_pct")
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)

	usage := func() int64 {
		if *cg == "" {
			t, _, idle := hostCPU()
			return (t - idle) * 10000 // jiffies (10 ms) to usec
		}
		return kvFile(*cg + "/cpu.stat")["usage_usec"]
	}
	prevU := usage()
	prevT := time.Now()
	pt, ps, _ := hostCPU()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case now := <-tick.C:
			u := usage()
			cores := float64(u-prevU) / float64(now.Sub(prevT).Microseconds())
			prevU, prevT = u, now
			t, s, _ := hostCPU()
			steal := 0.0
			if t > pt {
				steal = 100 * float64(s-ps) / float64(t-pt)
			}
			pt, ps = t, s
			mi := kvFile("/proc/meminfo")
			anon, file := int64(0), int64(0)
			if *cg != "" {
				ms := kvFile(*cg + "/memory.stat")
				anon, file = ms["anon"]>>20, ms["file"]>>20
			} else {
				anon = (mi["MemTotal"] - mi["MemAvailable"]) >> 10
			}
			fmt.Fprintf(f, "%d,%.3f,%d,%d,%d,%.2f\n", now.UnixMilli(), cores, anon, file, mi["MemAvailable"]>>10, steal)
		}
	}
}
