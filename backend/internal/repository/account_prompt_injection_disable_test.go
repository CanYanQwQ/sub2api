package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountPromptInjectionDisableAtomicQuery(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  string
		err  error
	}{
		{name: "keeps saved model content", row: `{"enabled":false,"models":{"m":{"enabled":true,"position":"append","prompt":"saved"}}}`},
		{name: "missing configuration", row: `{"enabled":false}`},
		{name: "missing account"},
		{name: "write failure", err: errors.New("database failure")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			query := mock.ExpectQuery(`WITH updated AS \( UPDATE accounts SET extra = jsonb_set\(jsonb_set\(COALESCE\(extra, '\{\}'::jsonb\), '\{system_prompt_injection\}'`).
				WithArgs(int64(17), nil, nil, service.SchedulerOutboxEventAccountChanged)
			if tc.err != nil {
				query.WillReturnError(tc.err)
			} else {
				rows := sqlmock.NewRows([]string{"config", "revision", "account_exists"})
				if tc.row != "" {
					rows.AddRow(tc.row, 1, true)
				} else {
					rows.AddRow(nil, 0, false)
				}
				query.WillReturnRows(rows)
			}
			repo := &accountRepository{sql: db}
			config, err := repo.DisableAccountPromptInjection(context.Background(), 17)
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
			} else if tc.row == "" {
				require.ErrorIs(t, err, service.ErrAccountNotFound)
			} else {
				require.NoError(t, err)
				require.False(t, config.Config.Enabled)
				require.EqualValues(t, 1, config.Revision)
				if tc.name == "keeps saved model content" {
					require.Equal(t, "saved", config.Config.Models["m"].Prompt)
				}
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestAccountPromptInjectionSaveAtomicConflict(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectQuery(`WITH updated AS`).WithArgs(int64(17), `{"enabled":false}`, int64(4), service.SchedulerOutboxEventAccountChanged).
		WillReturnRows(sqlmock.NewRows([]string{"config", "revision", "account_exists"}).AddRow(nil, 0, true))
	_, err = (&accountRepository{sql: db}).SaveAccountPromptInjection(context.Background(), 17, 4, service.AccountPromptInjectionConfig{})
	require.ErrorIs(t, err, service.ErrPromptInjectionConflict)
	require.NoError(t, mock.ExpectationsWereMet())
}
