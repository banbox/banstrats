package openinterest

import (
	"context"

	"github.com/banbox/banbot/orm"
	"github.com/banbox/banbot/orm/series"
	ormstorage "github.com/banbox/banbot/orm/storage"
)

const (
	SourceName             = "open_interest"
	DefaultTimeframe       = "1h"
	FieldValue             = "open_interest"
	FieldOpenInterestValue = "open_interest_value"
	FieldCirculatingSupply = "circulating_supply"
)

var Info = series.NewKLineSeriesInfo(SourceName, DefaultTimeframe, []orm.SeriesField{
	{Name: FieldValue, Type: "float", Role: "value"},
	{Name: FieldOpenInterestValue, Type: "float", Role: "value"},
	{Name: FieldCirculatingSupply, Type: "float", Role: "custom"},
})

type Row struct {
	TimeMS            int64
	OpenInterest      float64
	OpenInterestValue float64
	CirculatingSupply float64
}

func Save(ctx context.Context, storage *ormstorage.Storage, exs *orm.Instrument, rows []Row) error {
	records := make([]*orm.DataRecord, 0, len(rows))
	for _, row := range rows {
		records = append(records, &orm.DataRecord{
			TimeMS: row.TimeMS,
			Values: map[string]any{
				FieldValue:             row.OpenInterest,
				FieldOpenInterestValue: row.OpenInterestValue,
				FieldCirculatingSupply: row.CirculatingSupply,
			},
		})
	}
	if err := series.NewKLineSeriesStoreWithStorage(Info, storage).Write(ctx, exs, records); err != nil {
		return err
	}
	return nil
}

func Load(ctx context.Context, storage *ormstorage.Storage, exs *orm.Instrument, startMS, endMS int64, limit int) ([]*orm.DataSeries, error) {
	rows, err := series.NewKLineSeriesStoreWithStorage(Info, storage).Read(ctx, exs, startMS, endMS, limit)
	if err != nil {
		return nil, err
	}
	return rows, nil
}
