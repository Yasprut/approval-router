package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	routev1 "approvalrouter/api/route/v1"
	"approvalrouter/internal/review"
	"google.golang.org/grpc/status"
)

type observation struct {
	Case                                int
	Outcome, Version, Revision, Problem string
	Latency                             float64
}
type distribution struct {
	Count              int `json:"count"`
	P50, P95, P99, Max float64
}
type metricsSample struct {
	At     float64            `json:"at_seconds"`
	Values map[string]float64 `json:"values,omitempty"`
	Error  string             `json:"error,omitempty"`
}
type event struct {
	Action      string
	At, Seconds float64
	Revision    string `json:"revision,omitempty"`
	Error       string `json:"error,omitempty"`
}
type report struct {
	Started                                                                 time.Time
	Rate, InflightCap                                                       int
	DurationSeconds, DrainSeconds                                           float64
	Planned, Sent, GeneratorCapDrops, SchedulerDrops, Cancelled, BadReplies int
	Outcomes                                                                map[string]distribution
	Cases                                                                   map[string]map[string]int
	Versions                                                                map[string]int
	Metrics                                                                 []metricsSample
	Events                                                                  []event  `json:"events,omitempty"`
	Problems                                                                []string `json:"problems,omitempty"`
	ColdBaselineSeconds                                                     float64
	AbsenceSemanticsChecked                                                 bool
	PublicationLabelsChanged                                                bool
}

func quantiles(values []float64) distribution {
	if len(values) == 0 {
		return distribution{}
	}
	sort.Float64s(values)
	q := func(p float64) float64 { return values[int(math.Ceil(float64(len(values))*p))-1] }
	return distribution{Count: len(values), P50: q(.5), P95: q(.95), P99: q(.99), Max: values[len(values)-1]}
}

// Skip elapsed slots instead of sending a compensating burst. Skipped slots
// remain visible in accounting, even when the generator's scheduler is slow.
func dueSlot(index int, elapsed, interval time.Duration) (int, int) {
	due := int(elapsed / interval)
	if due > index {
		return due, due - index
	}
	return index, 0
}
func fetchMetrics(o options, at float64) metricsSample {
	sample := metricsSample{At: at, Values: map[string]float64{}}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "GET", o.admin+"/metrics", nil)
	if err != nil {
		sample.Error = err.Error()
		return sample
	}
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		sample.Error = err.Error()
		return sample
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		sample.Error = fmt.Sprintf("HTTP %d", response.StatusCode)
		return sample
	}
	scanner := bufio.NewScanner(io.LimitReader(response.Body, 2<<20))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) != 2 {
			continue
		}
		name := parts[0]
		if strings.Contains(name, "_bucket") {
			continue
		}
		if strings.HasPrefix(name, "router_") || strings.HasPrefix(name, "process_") || strings.HasPrefix(name, "go_memstats_heap_") || name == "go_goroutines" {
			if v, e := strconv.ParseFloat(parts[1], 64); e == nil {
				sample.Values[name] = v
			}
		}
	}
	if err := scanner.Err(); err != nil {
		sample.Error = err.Error()
	}
	return sample
}
func load(o options) error {
	if o.rate < 1 || o.rate > 10000 || o.cap < 1 || o.cap > 1024 || o.duration < time.Second || o.duration > 10*time.Minute || o.timeout <= 0 || o.timeout > 30*time.Second {
		return fmt.Errorf("rate, inflight, duration or timeout outside harness bounds")
	}
	planned := int(o.duration.Seconds() * float64(o.rate))
	if planned < 1 || planned > 1000000 {
		return fmt.Errorf("planned calls must be 1..1000000")
	}
	if o.changes && o.duration < 30*time.Second {
		return fmt.Errorf("changes require at least 30s")
	}
	if o.dependencyDelay < 0 || o.dependencyDelay > 20*time.Second || (o.dependencyDelay > 0 && (o.duration < 30*time.Second || o.changes)) {
		return fmt.Errorf("dependency delay requires a separate run of at least 30s, delay 0..20s")
	}
	b, err := os.ReadFile(o.suite)
	if err != nil {
		return err
	}
	suite, err := review.ParseSuite(b)
	if err != nil {
		return err
	}
	conn, err := connection(o)
	if err != nil {
		return err
	}
	defer conn.Close()
	client := routev1.NewRouteServiceClient(conn)
	if o.changes {
		if _, err = prepare(o); err != nil {
			return err
		}
	}
	cold := time.Now()
	normal, version, revision, err := baseline(o, client, suite)
	if err != nil {
		return err
	}
	rep := report{Rate: o.rate, InflightCap: o.cap, Planned: planned, DurationSeconds: o.duration.Seconds(), ColdBaselineSeconds: time.Since(cold).Seconds(), Outcomes: map[string]distribution{}, Cases: map[string]map[string]int{}, Versions: map[string]int{}}
	rep.PublicationLabelsChanged = o.labelChange
	oracles := map[string][]reference{revision: normal}
	versions := map[string]bool{version: true}
	var datestring, periodID string
	if o.changes {
		zone, _ := time.LoadLocation("Europe/Moscow")
		datestring = time.Now().In(zone).Format(time.DateOnly)
		periodID = o.version + "-probe"
		absentRev, err := absence(o, periodID, datestring)
		if err != nil {
			return err
		}
		absent, _, _, err := baseline(o, client, suite)
		if err != nil {
			return err
		}
		if err := checkEnterpriseAbsence(o, client); err != nil {
			return err
		}
		rep.AbsenceSemanticsChecked = true
		oracles[absentRev] = absent
		revision, err = cancelAbsence(o, periodID, datestring)
		if err != nil {
			return err
		}
		oracles[revision] = normal
		// This fresh isolated harness is the only absence writer. Pre-register both
		// revisions so replies racing the administrative response are still checked.
		n, err := strconv.ParseUint(revision, 10, 64)
		if err != nil {
			return err
		}
		oracles[strconv.FormatUint(n+1, 10)] = absent
		oracles[strconv.FormatUint(n+2, 10)] = normal
		versions[o.version] = true
	}
	results := make(chan observation, o.cap)
	slots := make(chan struct{}, o.cap)
	var workers sync.WaitGroup
	var observations sync.WaitGroup
	observations.Add(1)
	go func() {
		defer observations.Done()
		samples := map[string][]float64{}
		for result := range results {
			samples[result.Outcome] = append(samples[result.Outcome], result.Latency)
			c := suite.Checks[result.Case].ID
			if rep.Cases[c] == nil {
				rep.Cases[c] = map[string]int{}
			}
			rep.Cases[c][result.Outcome]++
			if result.Version != "" {
				rep.Versions[result.Version+"/"+result.Revision]++
			}
			if result.Problem != "" {
				rep.BadReplies++
				if len(rep.Problems) < 10 {
					rep.Problems = append(rep.Problems, result.Problem)
				}
			}
		}
		for outcome, values := range samples {
			rep.Outcomes[outcome] = quantiles(values)
		}
	}()
	start := time.Now()
	rep.Started = start.UTC()
	rep.Metrics = append(rep.Metrics, fetchMetrics(o, 0))
	stopMetrics := make(chan struct{})
	metricsDone := make(chan struct{})
	go func() {
		defer close(metricsDone)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopMetrics:
				return
			case <-ticker.C:
				rep.Metrics = append(rep.Metrics, fetchMetrics(o, time.Since(start).Seconds()))
			}
		}
	}()
	var events sync.WaitGroup
	if o.changes {
		events.Add(1)
		go func() {
			defer events.Done()
			actions := []func() (string, error){func() (string, error) { return absence(o, o.version+"-live", datestring) }, func() (string, error) { return cancelAbsence(o, o.version+"-live", datestring) }, func() (string, error) { _, err := publish(o); return "", err }}
			names := []string{"confirm_absence", "cancel_absence", "preview_and_publish"}
			for i, action := range actions {
				until := start.Add(o.duration * time.Duration(i+1) / 4)
				if wait := time.Until(until); wait > 0 {
					time.Sleep(wait)
				}
				at := time.Since(start).Seconds()
				r, err := action()
				e := event{Action: names[i], At: at, Seconds: time.Since(start).Seconds() - at, Revision: r}
				if err != nil {
					e.Error = err.Error()
				}
				rep.Events = append(rep.Events, e)
			}
		}()
	}
	if o.dependencyDelay > 0 {
		events.Add(1)
		go func() {
			defer events.Done()
			for i, delay := range []time.Duration{o.dependencyDelay, 0} {
				if wait := time.Until(start.Add(o.duration * time.Duration(i+1) / 3)); wait > 0 {
					time.Sleep(wait)
				}
				at := time.Since(start).Seconds()
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				r, _ := http.NewRequestWithContext(ctx, "GET", "http://load-proxy:8090/control?delay_ms="+strconv.FormatInt(delay.Milliseconds(), 10), nil)
				response, err := http.DefaultClient.Do(r)
				if response != nil {
					response.Body.Close()
					if response.StatusCode != 200 {
						err = fmt.Errorf("HTTP %d", response.StatusCode)
					}
				}
				cancel()
				e := event{Action: "dependency_delay_" + delay.String(), At: at, Seconds: time.Since(start).Seconds() - at}
				if err != nil {
					e.Error = err.Error()
				}
				rep.Events = append(rep.Events, e)
			}
		}()
	}
	interval := time.Second / time.Duration(o.rate)
	for index := 0; index < planned; index++ {
		at := start.Add(time.Duration(index) * interval)
		if wait := time.Until(at); wait > 0 {
			timer := time.NewTimer(wait)
			<-timer.C
		}
		next, missed := dueSlot(index, time.Since(start), interval)
		if next >= planned {
			rep.SchedulerDrops += planned - index
			break
		}
		rep.SchedulerDrops += missed
		index = next
		select {
		case slots <- struct{}{}:
		default:
			rep.GeneratorCapDrops++
			continue
		}
		c := index % len(suite.Checks)
		cancelCall := o.cancelEvery > 0 && (index+1)%o.cancelEvery == 0
		if cancelCall {
			rep.Cancelled++
		}
		rep.Sent++
		workers.Add(1)
		go func(c int, cancelCall bool) {
			defer workers.Done()
			defer func() { <-slots }()
			ctx, cancel := context.WithTimeout(context.Background(), o.timeout)
			defer cancel()
			var timer *time.Timer
			if cancelCall {
				timer = time.AfterFunc(2*time.Millisecond, cancel)
				defer timer.Stop()
			}
			begin := time.Now()
			r, err := client.CalculateRoute(ctx, request(suite.Checks[c]))
			result := observation{Case: c, Latency: time.Since(begin).Seconds() * 1000}
			if err != nil {
				result.Outcome = status.Code(err).String()
				if r != nil {
					result.Problem = "response together with RPC error"
				}
			} else {
				result.Outcome = "ready"
				if r.GetUnresolved() != nil {
					result.Outcome = "unresolved"
				}
				if err := routev1.ValidateRouteCalculation(r); err != nil {
					result.Problem = err.Error()
				} else {
					result.Version = r.Context.ConfigurationVersionId
					result.Revision = r.Context.AvailabilityVersionId
					hashes, known := oracles[result.Revision]
					expectedHash := ""
					if known {
						expectedHash = hashes[c].hash
						if o.labelChange && result.Version == o.version {
							expectedHash = hashes[c].renamedHash
						}
					}
					if !versions[result.Version] || !known || expectedHash != bodyHash(r) {
						result.Problem = fmt.Sprintf("%s: route/version differs from sequential reference (%s/%s)", suite.Checks[c].ID, result.Version, result.Revision)
					}
				}
			}
			results <- result
		}(c, cancelCall)
	}
	if wait := time.Until(start.Add(o.duration)); wait > 0 {
		time.Sleep(wait)
	}
	drain := time.Now()
	workers.Wait()
	close(results)
	observations.Wait()
	rep.DrainSeconds = time.Since(drain).Seconds()
	events.Wait()
	close(stopMetrics)
	<-metricsDone
	rep.Metrics = append(rep.Metrics, fetchMetrics(o, time.Since(start).Seconds()))
	if err = save(o.output, rep); err != nil {
		return err
	}
	fmt.Printf("rate=%d planned=%d sent=%d cap_drops=%d scheduler_drops=%d bad=%d outcomes=%v\n", o.rate, rep.Planned, rep.Sent, rep.GeneratorCapDrops, rep.SchedulerDrops, rep.BadReplies, rep.Outcomes)
	if rep.BadReplies != 0 {
		return fmt.Errorf("invalid or inconsistent replies: %d", rep.BadReplies)
	}
	for _, e := range rep.Events {
		if e.Error != "" {
			return fmt.Errorf("event %s: %s", e.Action, e.Error)
		}
	}
	return nil
}
