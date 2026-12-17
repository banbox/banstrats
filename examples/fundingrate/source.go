package fundingrate

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/banbox/banbot/data/source"
	exgvenue "github.com/banbox/banbot/exg/venue"
	"github.com/banbox/banbot/orm"
	"github.com/banbox/banbot/strat"
	"github.com/banbox/banexg"
	utils2 "github.com/banbox/banexg/utils"
)

// SourceName 不能使用内置名 "funding_rate"：banbot v0.7.x 起内置资金费率源已占用该名称，
// 重复注册会在 init 阶段 panic。
const (
	SourceName       = "funding_rate_demo"
	DefaultTimeframe = "8h"
	DefaultLimit     = 1000
)

var Info = &orm.SeriesInfo{
	Name:      SourceName,
	TimeFrame: DefaultTimeframe,
	Binding: orm.SeriesBinding{
		Table:      "funding_rate_demo",
		TimeColumn: "ts",
		EndColumn:  "end_ms",
		SIDColumn:  "sid",
		Fields: []orm.SeriesField{
			{Name: "rate", Type: "float", Role: "value"},
		},
	},
}

type FetchFunc func(ctx context.Context, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, error)

func init() {
	if err := RegisterDefaultSource(); err != nil {
		panic(fmt.Sprintf("register %s: %v", SourceName, err))
	}
}

// RegisterDefaultSource registers the source definition; every Runtime builds its own Source and binds its
// data venues through BindEnv.
func RegisterDefaultSource() error {
	return source.RegisterDataSourceFactory(SourceName, func() source.DataSource { return NewSource() })
}

// Source is the funding rate demo data source. The runtime hands it the data venue of each instrument.
type Source struct {
	mu  sync.RWMutex
	env source.Env
}

func NewSource() *Source { return &Source{} }

func (s *Source) Info() *orm.SeriesInfo { return Info }

// BindEnv implements source.EnvBinder.
func (s *Source) BindEnv(env source.Env) {
	s.mu.Lock()
	s.env = env
	s.mu.Unlock()
}

func (s *Source) FetchHistory(ctx context.Context, sub *strat.DataSub, startMS, endMS int64) ([]*orm.DataRecord, error) {
	return FetchHistoryWith(ctx, sub, startMS, endMS, s.fetchFunc(sub))
}

// SubscribeLive is a no-op: this demo source only backfills history.
func (s *Source) SubscribeLive(ctx context.Context, subs []*strat.DataSub, sink source.DataSink) error {
	return ctx.Err()
}

// fetchFunc builds the default FetchFunc of one subscription: the exchange is the data venue of its instrument.
func (s *Source) fetchFunc(sub *strat.DataSub) FetchFunc {
	return func(ctx context.Context, symbol string, since int64, limit int, params map[string]interface{}) ([]*banexg.FundingRate, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.mu.RLock()
		env := s.env
		s.mu.RUnlock()
		if env == nil || sub == nil || sub.Ins == nil {
			return nil, fmt.Errorf("data venue is not configured")
		}
		exchange := env.DataVenue(sub.Ins)
		if exchange == nil {
			return nil, fmt.Errorf("data venue is not configured")
		}
		fetcher, err := exgvenue.Require[banexg.FundingFetcher](exchange)
		if err != nil {
			return nil, err
		}
		rows, err := fetcher.FetchFundingRateHistory(symbol, since, limit, params)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return rows, nil
	}
}

var _ source.DataSource = (*Source)(nil)
var _ source.EnvBinder = (*Source)(nil)

func FetchHistoryWith(ctx context.Context, sub *strat.DataSub, startMS, endMS int64, fetch FetchFunc) ([]*orm.DataRecord, error) {
	if fetch == nil {
		return nil, wrapErr(sub, "fetch", "fetch function is required")
	}
	normalized, err := validateSub(sub)
	if err != nil {
		return nil, err
	}
	if startMS <= 0 {
		return nil, wrapErr(normalized, "request", "start time is required")
	}
	if endMS <= startMS {
		return nil, wrapErr(normalized, "request", "end time must be greater than start time")
	}
	intervalMS := int64(utils2.TFToSecs(Info.TimeFrame)) * 1000
	rowsByTime := make(map[int64]*orm.DataRecord)
	for cursor := startMS; cursor < endMS; {
		pageEnd := cursor + intervalMS*DefaultLimit
		if pageEnd > endMS {
			pageEnd = endMS
		}
		page, err := fetch(ctx, normalized.Ins.Symbol, cursor, DefaultLimit, map[string]interface{}{banexg.ParamUntil: pageEnd - 1})
		if err != nil {
			return nil, wrapErr(normalized, "fetch", "%v", err)
		}
		for _, item := range page {
			if item == nil {
				continue
			}
			if item.Timestamp < cursor || item.Timestamp >= pageEnd {
				continue
			}
			if item.Symbol != "" && item.Symbol != normalized.Ins.Symbol {
				return nil, wrapErr(normalized, "parse", "symbol %q does not match sub symbol %q", item.Symbol, normalized.Ins.Symbol)
			}
			rowsByTime[item.Timestamp] = &orm.DataRecord{
				TimeMS: item.Timestamp,
				EndMS:  item.Timestamp + intervalMS,
				Closed: true,
				Values: map[string]any{
					"rate": item.FundingRate,
				},
			}
		}
		cursor = pageEnd
	}
	rows := make([]*orm.DataRecord, 0, len(rowsByTime))
	for _, row := range rowsByTime {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].TimeMS < rows[j].TimeMS })
	return rows, nil
}

func validateSub(sub *strat.DataSub) (*strat.DataSub, error) {
	normalized, err := source.NormalizeDataSub(Info, sub)
	if err != nil {
		return nil, wrapErr(sub, "request", "%v", err)
	}
	return normalized, nil
}

func wrapErr(sub *strat.DataSub, phase, format string, args ...any) error {
	symbol := ""
	timeframe := Info.TimeFrame
	if sub != nil {
		if sub.Ins != nil {
			symbol = sub.Ins.Symbol
		}
		if sub.TimeFrame != "" {
			timeframe = sub.TimeFrame
		}
	}
	return fmt.Errorf("source=%s symbol=%s timeframe=%s phase=%s: %s",
		SourceName, symbol, timeframe, phase, fmt.Sprintf(format, args...))
}
