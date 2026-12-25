//go:build integration

package repository

import (
	"database/sql"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSubsiteLegacyNullableMultipliers(t *testing.T) {
	db, err := sql.Open("postgres", integrationDSN)
	require.NoError(t, err)
	// Keep the temporary-table fixture on one connection, isolated from public tables.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	ctx := t.Context()
	_, err = db.ExecContext(ctx, `
		CREATE TEMP TABLE groups (id BIGINT PRIMARY KEY, name TEXT NOT NULL, deleted_at TIMESTAMPTZ, status TEXT NOT NULL, rate_multiplier NUMERIC NOT NULL);
		CREATE TEMP TABLE users (id BIGINT PRIMARY KEY, subsite_id BIGINT, deleted_at TIMESTAMPTZ, status TEXT NOT NULL);
		CREATE TEMP TABLE subsites (id BIGINT PRIMARY KEY, owner_user_id BIGINT NOT NULL, status TEXT NOT NULL, markup_rate NUMERIC NOT NULL);
		CREATE TEMP TABLE subsite_groups (subsite_id BIGINT NOT NULL, group_id BIGINT NOT NULL, enabled BOOLEAN NOT NULL, display_name TEXT NOT NULL, purchase_multiplier NUMERIC, sell_multiplier NUMERIC, markup_override NUMERIC, updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW());
		CREATE TEMP TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		SET search_path TO pg_temp;
		INSERT INTO users VALUES (1,NULL,NULL,'active'),(2,3,NULL,'active');
		INSERT INTO subsites VALUES (3,1,'active',0.35);
		INSERT INTO settings VALUES ('subsites_enabled','true')`)
	require.NoError(t, err)
	cases := []struct {
		name                   string
		purchase, sale         any
		wantPurchase, wantSale float64
	}{
		{"null", nil, nil, 1, 1},
		{"zero", 0, 0, 0, 0},
		{"legacy", 0.7, 1.2, 0.7, 1.2},
		{"null-sale", 0.6, nil, 0.6, 1},
		{"null-purchase", nil, 1.4, 1, 1.4},
		{"zero-purchase-null-sale", 0, nil, 0, 1},
	}
	for index, tc := range cases {
		groupID := int64(index + 10)
		_, err := db.ExecContext(ctx, `INSERT INTO groups VALUES ($1,$2,NULL,'active',1.25)`, groupID, tc.name)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `INSERT INTO subsite_groups(subsite_id,group_id,enabled,display_name,purchase_multiplier,sell_multiplier,markup_override) VALUES (3,$1,true,$2,$3,$4,0.4)`, groupID, tc.name, tc.purchase, tc.sale)
		require.NoError(t, err)
	}

	groups, err := (&subsiteRepository{db: db}).Groups(ctx, 3)
	require.NoError(t, err)
	require.Len(t, groups, len(cases))
	for index, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			groupID := int64(index + 10)
			group := groups[index]
			require.Equal(t, groupID, group.GroupID)
			require.Equal(t, tc.wantPurchase, group.PurchaseMultiplier)
			require.Equal(t, tc.wantSale, group.SellMultiplier)
			require.NotNil(t, group.MarkupOverride)
			require.Equal(t, 0.4, *group.MarkupOverride)

			terms, owned, err := (&userGroupRateRepository{db: db}).getSubsiteBillingTerms(ctx, 2, groupID)
			require.NoError(t, err)
			require.True(t, owned)
			require.NotNil(t, terms)
			require.Equal(t, int64(1), terms.AgentUserID)
			require.Equal(t, groupID, terms.GroupID)
			require.Equal(t, tc.wantPurchase, terms.PurchaseMultiplier)
			require.Equal(t, tc.wantSale, terms.SellMultiplier)
			require.Equal(t, 1.25, terms.CustomerRateMultiplier)
		})
	}
	var purchase, sale sql.NullFloat64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT purchase_multiplier,sell_multiplier FROM subsite_groups WHERE group_id=10`).Scan(&purchase, &sale))
	require.False(t, purchase.Valid)
	require.False(t, sale.Valid)

	for _, tc := range []struct {
		name     string
		groupID  int64
		sale     float64
		wantSale float64
		reject   bool
	}{
		{"edit-null", 10, 1.2, 1.2, false},
		{"reject-below-null-default", 10, 0.9, 1.2, true},
		{"edit-zero", 11, 0, 0, false},
		{"reject-below-legacy", 12, 0.6, 1.2, true},
		{"edit-legacy", 12, 0.8, 0.8, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			markup := 0.4
			err := (&subsiteRepository{db: db}).SetGroup(ctx, 3, 1, false, service.SubsiteGroup{
				GroupID: tc.groupID, Enabled: true, DisplayName: "edited", PurchaseMultiplier: 0,
				SellMultiplier: tc.sale, MarkupOverride: &markup,
			})
			if tc.reject {
				require.ErrorIs(t, err, service.ErrSubsiteForbidden)
			} else {
				require.NoError(t, err)
			}
			var got float64
			require.NoError(t, db.QueryRowContext(ctx, `SELECT sell_multiplier FROM subsite_groups WHERE group_id=$1`, tc.groupID).Scan(&got))
			require.Equal(t, tc.wantSale, got)
		})
	}
	require.NoError(t, db.QueryRowContext(ctx, `SELECT purchase_multiplier FROM subsite_groups WHERE group_id=10`).Scan(&purchase))
	require.False(t, purchase.Valid)
}
