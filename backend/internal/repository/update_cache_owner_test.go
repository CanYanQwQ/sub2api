package repository

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUpdateCacheUsesOwnerNamespace(t *testing.T) {
	require.Equal(t, "update:canyanqwq:sub2api:latest", updateCacheKey)
	require.NotEqual(t, "update:latest", updateCacheKey)
}
