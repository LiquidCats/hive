package values_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/values"
)

func TestCeremonyType_String(t *testing.T) {
	t.Parallel()

	// The database stores these texts.
	assert.Equal(t, "registration", values.CeremonyTypeRegistration.String())
	assert.Equal(t, "login", values.CeremonyTypeLogin.String())
	assert.Equal(t, "unknown", values.CeremonyType(99).String())
}
