package metrics

import (
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/hist"
)

// Limits on what the lib may create, because lib code is not trusted for cardinality.
const (
	maxLibNames  = 64
	maxLibSeries = 512
)

var (
	libName  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
	libLabel = regexp.MustCompile(`^[A-Za-z0-9_.:-]{0,32}$`)
)

// Kinds of lib metric.
const (
	KindCounter = "counter"
	KindGauge   = "gauge"
	KindHist    = "histogram"
)

type libSeries struct {
	val float64
	h   *hist.H
}

// LibMetrics holds the metrics the lib makes with the metric_* efuns. Each is exported
// as wheal_lib_<name>, with one optional label "label". A name keeps the kind of its
// first use. Histogram values are in the lib's own unit.
type LibMetrics struct {
	mu     sync.Mutex
	kinds  map[string]string
	series map[string]map[string]*libSeries // name -> label -> series
	n      int
}

func (l *LibMetrics) get(kind, name, label string) (*libSeries, error) {
	if !libName.MatchString(name) {
		return nil, errors.New("metric name must be lower case letters, digits and _, starting with a letter, up to 48 long")
	}
	if !libLabel.MatchString(label) {
		return nil, errors.New("metric label must be up to 32 of letters, digits and _ . : -")
	}
	if l.kinds == nil {
		l.kinds, l.series = map[string]string{}, map[string]map[string]*libSeries{}
	}
	if k, ok := l.kinds[name]; ok && k != kind {
		return nil, fmt.Errorf("metric %s is a %s, not a %s", name, k, kind)
	} else if !ok {
		if len(l.kinds) >= maxLibNames {
			return nil, errors.New("too many metrics")
		}
		l.kinds[name], l.series[name] = kind, map[string]*libSeries{}
	}
	s := l.series[name][label]
	if s == nil {
		if l.n >= maxLibSeries {
			return nil, errors.New("too many metric series")
		}
		s = &libSeries{}
		if kind == KindHist {
			s.h = hist.New(0.001, 0.01, 0.1, 1, 10, 100, 1000, 10000)
		}
		l.series[name][label] = s
		l.n++
	}
	return s, nil
}

// Record applies one lib metric call: counter adds v (v >= 0), gauge sets v, histogram observes v.
func (l *LibMetrics) Record(kind, name, label string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || (kind != KindGauge && v < 0) || v > 1e9 || v < -1e15 {
		return errors.New("metric value out of range")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s, err := l.get(kind, name, label)
	if err != nil {
		return err
	}
	switch kind {
	case KindCounter:
		s.val += v
	case KindGauge:
		s.val = v
	case KindHist:
		s.h.Observe(time.Duration(v * float64(time.Second)))
	}
	return nil
}

func (l *LibMetrics) write(w io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	names := make([]string, 0, len(l.kinds))
	for n := range l.kinds {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		full := "wheal_lib_" + n
		fmt.Fprintf(w, "# HELP %s Metric made by the lib.\n# TYPE %s %s\n", full, full, l.kinds[n])
		labels := make([]string, 0, len(l.series[n]))
		for lb := range l.series[n] {
			labels = append(labels, lb)
		}
		sort.Strings(labels)
		for _, lb := range labels {
			s, frag := l.series[n][lb], ""
			if lb != "" {
				frag = fmt.Sprintf(`label="%s"`, esc(lb))
			}
			if s.h != nil {
				s.h.Write(w, full, frag)
			} else if frag != "" {
				fmt.Fprintf(w, "%s{%s} %g\n", full, frag, s.val)
			} else {
				fmt.Fprintf(w, "%s %g\n", full, s.val)
			}
		}
	}
}
