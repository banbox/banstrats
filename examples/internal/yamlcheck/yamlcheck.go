// Package yamlcheck loads example YAML overlays through the real banbot unified
// loader and rebuilds the runner.Config the factor entry point derives from a
// run_policy item, so unit tests validate examples without a database or network.
//
// Draft mirrors the draft stage of banbot's factor config builder (decision
// timeframe, params, prices/decision/research/universe/portfolio blocks,
// expressions, manifest) and ends with runner.ValidateStaticConfig. Archive and
// storage resolution, account execution units and resource assembly are out of
// scope: tests inject a synthetic Snapshot when they need to construct builders.
package yamlcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	botconfig "github.com/banbox/banbot/config"
	"github.com/banbox/banbot/core"
	"github.com/banbox/banbot/execution/dnum"
	finputs "github.com/banbox/banbot/factor/inputs"
	fportfolio "github.com/banbox/banbot/factor/portfolio"
	"github.com/banbox/banbot/factor/research"
	"github.com/banbox/banbot/factor/runner"
	"github.com/banbox/banbot/orm"
	"github.com/banbox/banexg/utils"
	"github.com/go-viper/mapstructure/v2"
)

// Load merges overlays (relative paths) with the real unified YAML loader, without
// the default configs or a data directory.
func Load(dataDir string, paths ...string) (*botconfig.Spec, error) {
	spec, err := botconfig.LoadSpec(&botconfig.LoadOptions{NoDefault: true, DataDir: dataDir, Configs: botconfig.ArrString(paths), TimeRangeOptional: true}, false)
	if err != nil {
		return nil, err
	}
	return spec, nil
}

// Decode strictly decodes a YAML block into target with the same field matching
// as the banbot factor config builder (case and underscore insensitive, unknown
// keys rejected, floats refused for integer fields).
func Decode(fields map[string]any, target any) error {
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		Result: target, ErrorUnused: true,
		MatchName: func(key, field string) bool { return strings.EqualFold(strings.ReplaceAll(key, "_", ""), field) },
		DecodeHook: func(from, to reflect.Type, value any) (any, error) {
			if to == reflect.TypeOf(json.RawMessage{}) {
				return json.Marshal(value)
			}
			if from != nil && (from.Kind() == reflect.Float32 || from.Kind() == reflect.Float64) && to.Kind() >= reflect.Int && to.Kind() <= reflect.Int64 {
				return nil, fmt.Errorf("integer configuration field cannot accept a floating point value")
			}
			if to == reflect.TypeOf((*float64)(nil)) && value != nil {
				v := reflect.ValueOf(value)
				switch v.Kind() {
				case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
					f := float64(v.Int())
					return &f, nil
				case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
					f := float64(v.Uint())
					return &f, nil
				case reflect.Float32, reflect.Float64:
					f := v.Float()
					return &f, nil
				}
			}
			if to == reflect.TypeOf(dnum.Dec{}) {
				switch n := value.(type) {
				case string:
					return dnum.NewFromString(n)
				case float64:
					return dnum.NewFromFloat(n), nil
				case int:
					return dnum.NewFromInt(int64(n)), nil
				}
			}
			return value, nil
		},
	})
	if err != nil {
		return err
	}
	return decoder.Decode(fields)
}

// Draft derives and statically validates the runner.Config of the index-th factor
// run_policy item in a weights replay.
func Draft(spec *botconfig.Spec, index int) (runner.Config, error) {
	u := spec.View()
	var policy *botconfig.RunPolicyConfig
	seen := 0
	for _, item := range u.Policies {
		if item.Engine != botconfig.EngineFactor {
			continue
		}
		if seen == index {
			policy = item
			break
		}
		seen++
	}
	if policy == nil {
		return runner.Config{}, errors.New("yamlcheck: no such factor policy")
	}
	c := runner.Config{
		Mode:           runner.Weights,
		AccountConfig:  runner.AccountConfig{InitialNAV: 10000},
		DecisionConfig: runner.DecisionConfig{LatencyMS: 1, ExpiryMS: 60000, Definition: policy.Name, Factor: research.DefaultMomentumVolConfig()},
		OutputConfig:   runner.OutputConfig{MaxRecords: 100000, MaxPending: 64},
	}
	c.Manifest = research.ManifestSpec{CodeRevision: core.Version, Currency: "USD", Portfolio: research.PortfolioDefinition{K: 10, LongNotional: .5, ShortNotional: .5, Mode: fportfolio.Full}}
	if u.BaseCurrency != "" {
		c.Manifest.Currency = u.BaseCurrency
	}
	timeframe := "1h"
	frames := policy.RunTimeframes
	if len(frames) == 0 {
		frames = u.RunTimeframes
	}
	if len(frames) > 1 {
		return c, errors.New("one decision timeframe is required")
	}
	if len(frames) == 1 {
		timeframe = frames[0]
	}
	seconds, err := utils.TFToSecSafe(timeframe)
	if err != nil || seconds <= 0 {
		return c, fmt.Errorf("invalid decision timeframe %q", timeframe)
	}
	c.DecisionInterval, c.Factor.TimeFrame = int64(seconds)*1000, timeframe
	c.Manifest.Labels = []research.LabelSpec{{Name: timeframe, Kind: research.ExecutableReturn, Horizon: c.DecisionInterval, PeriodsPerYear: 365.25 * 86400000 / float64(c.DecisionInterval)}}
	c.StrategyID, c.AccountID = policy.StrategyID, policy.Account
	if c.StrategyID == "" {
		c.StrategyID = policy.Name
	}
	if c.AccountID == "" && u.Accounts["default"] == nil {
		for _, name := range slices.Sorted(maps.Keys(u.Accounts)) {
			if account := u.Accounts[name]; account != nil && !account.NoTrade {
				c.AccountID = name
				break
			}
		}
	}
	if c.AccountID == "" {
		c.AccountID = "default"
	}
	for key, value := range policy.Params {
		switch key {
		case "window":
			if value != float64(int(value)) {
				return c, errors.New("factor window must be an integer")
			}
			c.Factor.Window = int(value)
		case "k":
			if value != float64(int(value)) {
				return c, errors.New("factor k must be an integer")
			}
			c.Manifest.Portfolio.K = int(value)
		case "swapPerBars", "holdBars":
			return c, fmt.Errorf("%s has ambiguous semantics", key)
		}
	}
	fields := map[string]any{}
	for key, value := range policy.Factor {
		switch key {
		case "archive", "portfolio", "decision", "research", "universe", "rolling_universe":
		default:
			fields[key] = value
		}
	}
	if err := Decode(fields, &c); err != nil {
		return c, err
	}
	if policy.Factor["universe"] != nil && policy.Factor["rolling_universe"] != nil {
		return c, errors.New("universe and rolling_universe cannot both be set")
	}
	for _, key := range []string{"universe", "rolling_universe"} {
		if raw, ok := policy.Factor[key].(map[string]any); ok {
			var rolling finputs.RollingUniverseConfig
			if err := Decode(raw, &rolling); err != nil {
				return c, err
			}
			c.RollingUniverse = &rolling
		}
	}
	if portfolio, ok := policy.Factor["portfolio"].(map[string]any); ok {
		if portfolio["universe"] != nil && portfolio["rolling_universe"] != nil {
			return c, errors.New("portfolio.universe and portfolio.rolling_universe cannot both be set")
		}
		copied := make(map[string]any, len(portfolio))
		for key, value := range portfolio {
			if key == "rolling_universe" {
				key = "universe"
			}
			copied[key] = value
		}
		if err := Decode(copied, &c.Manifest.Portfolio); err != nil {
			return c, err
		}
		if err := c.Manifest.Portfolio.ValidatePolicy(); err != nil {
			return c, err
		}
	}
	if decision, ok := policy.Factor["decision"].(map[string]any); ok {
		if enabled, _ := decision["source_event_decisions"].(bool); enabled {
			source, _ := decision["source"].(string)
			clockFrame, _ := decision["timeframe"].(string)
			if source == "" || clockFrame == "" {
				return c, errors.New("source-event decisions require explicit decision.source and decision.timeframe")
			}
			c.Factor.Source, c.Factor.TimeFrame = source, clockFrame
		} else if decision["source"] != nil || decision["timeframe"] != nil {
			return c, errors.New("decision.source/timeframe require source_event_decisions")
		}
		mapped := map[string]string{"interval_ms": "DecisionInterval", "delay_ms": "DecisionDelayMS", "latency_ms": "LatencyMS", "expiry_ms": "ExpiryMS", "max_pending": "MaxPending", "source_event_decisions": "SourceEventDecisions"}
		for key, value := range decision {
			if key == "source" || key == "timeframe" {
				continue
			}
			name := mapped[key]
			if name == "" {
				return c, fmt.Errorf("unsupported decision key %s", key)
			}
			if err := Decode(map[string]any{name: value}, &c); err != nil {
				return c, err
			}
		}
	}
	if researchFields, ok := policy.Factor["research"].(map[string]any); ok {
		for key, value := range researchFields {
			switch key {
			case "labels":
				if err := Decode(map[string]any{"Labels": value}, &c.Manifest); err != nil {
					return c, err
				}
			case "label_wait_ms":
				if err := Decode(map[string]any{"LabelWaitMS": value}, &c); err != nil {
					return c, err
				}
			case "panel":
				mode, isString := value.(string)
				mode = strings.ToLower(strings.TrimSpace(mode))
				if !isString || mode != "" && mode != "all" && mode != "none" {
					return c, fmt.Errorf("research.panel must be all or none, got %v", value)
				}
				if c.Panel = mode; mode == "all" {
					c.Panel = ""
				}
			default:
				return c, fmt.Errorf("unsupported research key %s", key)
			}
		}
	}
	if c.Expressions != nil {
		// policy.name identifies a strategy; only factor.definition selects a Go builder.
		explicitDefinition := false
		for key := range policy.Factor {
			explicitDefinition = explicitDefinition || strings.EqualFold(key, "definition")
		}
		if !explicitDefinition {
			c.Definition = ""
		}
		if c.Expressions.TimeFrame == "" {
			c.Expressions.TimeFrame = timeframe
		}
		if c.Expressions.TimeFrame != timeframe {
			return c, errors.New("expressions.timeframe must match run_timeframes")
		}
	}
	if c.Manifest.Parameters == nil {
		c.Manifest.Parameters = map[string]float64{}
	}
	for key, value := range policy.Params {
		c.Manifest.Parameters[key] = value
	}
	if funding, ok := u.Execution["funding_policy"].(string); ok {
		c.Manifest.Costs.FundingPolicy = funding
	}
	if funding, ok := u.AccountExecution[c.AccountID]["funding_policy"].(string); ok {
		c.Manifest.Costs.FundingPolicy = funding
	}
	if c.Manifest.Costs.FundingPolicy == "required-stream" || c.Manifest.Costs.FundingPolicy == "storage" {
		// The storage replay binds the built-in funding stream unless one is named.
		c.FundingSource = orm.SeriesSourceFundingRate
	}
	if err := runner.ValidateStaticConfig(c); err != nil {
		return c, err
	}
	return c, nil
}
