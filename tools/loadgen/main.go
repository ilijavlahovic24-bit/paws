package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

type event struct {
	EventID   string `json:"event_id"`
	Meter     string `json:"meter"`
	Quantity  int64  `json:"quantity"`
	EventTime string `json:"event_time"`
}

func post(c *http.Client, url, key string, evs []event) (code, accepted, rejected int, err error) {
	body, _ := json.Marshal(map[string]any{"events": evs})
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return 0, 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, 0, 0, nil
	}
	var out struct {
		Accepted int               `json:"accepted"`
		Rejected []json.RawMessage `json:"rejected"`
	}
	json.NewDecoder(resp.Body).Decode(&out)
	return 200, out.Accepted, len(out.Rejected), nil
}

func pct(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	return d[int(float64(len(d)-1)*p)]
}

func main() {
	url := flag.String("url", "http://localhost:8092/v1/events", "ingestion endpoint")
	key := flag.String("key", "", "API ključ")
	total := flag.Int("n", 5000, "ukupno događaja")
	batch := flag.Int("batch", 100, "događaja po zahtevu")
	workers := flag.Int("c", 4, "paralelnih radnika")
	dup := flag.Float64("dup", 0.10, "udeo duplikata (ponovljeni event_id)")
	flag.Parse()
	if *key == "" {
		fmt.Println("potreban je -key")
		os.Exit(1)
	}

	meters := []string{"api_calls", "storage_gb", "compute_seconds"}
	runID := time.Now().UnixNano()
	now := time.Now().UTC().Format(time.RFC3339)

	evs := make([]event, *total)
	unique := 0
	for i := range evs {
		var id string
		if i > 0 && rand.Float64() < *dup {
			id = evs[rand.Intn(i)].EventID // duplicate od earlier event
		} else {
			id = fmt.Sprintf("lg-%d-%d", runID, i)
			unique++
		}
		evs[i] = event{EventID: id, Meter: meters[rand.Intn(len(meters))], Quantity: int64(1 + rand.Intn(10)), EventTime: now}
	}

	jobs := make(chan []event)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var lat []time.Duration
	var accepted, rejected, throttled, failed int64
	client := &http.Client{Timeout: 10 * time.Second}

	start := time.Now()
	for w := 0; w < *workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range jobs {
				for attempt := 0; attempt < 5; attempt++ {
					t0 := time.Now()
					code, acc, rej, err := post(client, *url, *key, b)
					d := time.Since(t0)
					if err != nil || (code != 200 && code != 429) {
						atomic.AddInt64(&failed, 1)
						break
					}
					if code == 429 {
						atomic.AddInt64(&throttled, 1)
						time.Sleep(time.Second)
						continue
					}
					mu.Lock()
					lat = append(lat, d)
					mu.Unlock()
					atomic.AddInt64(&accepted, int64(acc))
					atomic.AddInt64(&rejected, int64(rej))
					break
				}
			}
		}()
	}
	for i := 0; i < len(evs); i += *batch {
		end := i + *batch
		if end > len(evs) {
			end = len(evs)
		}
		jobs <- evs[i:end]
	}
	close(jobs)
	wg.Wait()
	elapsed := time.Since(start)

	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	fmt.Printf("send: %d events (%d unique, %d duplicates)\n", *total, unique, *total-unique)
	fmt.Printf("accepted: %d, rejected: %d, 429 responses: %d, failed requests: %d\n", accepted, rejected, throttled, failed)
	fmt.Printf("duration: %s, throughput: %.0f events/s\n", elapsed.Round(time.Millisecond), float64(accepted)/elapsed.Seconds())
	fmt.Printf("latency per requestq: p50=%s p95=%s p99=%s\n", pct(lat, 0.50), pct(lat, 0.95), pct(lat, 0.99))
}
