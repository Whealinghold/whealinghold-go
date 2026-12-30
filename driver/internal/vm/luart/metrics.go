package luart

import (
	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// registerMetricEfuns adds metric_count, metric_gauge and metric_observe: the lib's own
// numbers on the driver's /metrics page. A host that does not take metrics ignores them.
func (r *Runtime) registerMetricEfuns(efuns map[string]lua.LGFunction) {
	rec := func(kind string, def float64) lua.LGFunction {
		return func(ls *lua.LState) int {
			name, v, label := ls.CheckString(1), float64(ls.OptNumber(2, lua.LNumber(def))), ls.OptString(3, "")
			if h, ok := r.host.(vm.MetricsHost); ok {
				if err := h.Metric(kind, name, label, v); err != nil {
					ls.RaiseError("%s", err)
				}
			}
			return 0
		}
	}
	efuns["metric_count"] = rec("counter", 1)
	efuns["metric_gauge"] = func(ls *lua.LState) int { ls.CheckNumber(2); return rec("gauge", 0)(ls) }
	efuns["metric_observe"] = func(ls *lua.LState) int { ls.CheckNumber(2); return rec("histogram", 0)(ls) }
}
