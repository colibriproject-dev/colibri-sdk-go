package restserver

import (
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A middleware that verifies the value of one getter and another that trusts the value of the
// other must see the same one, or a repeated header such as Authorization skips the check.
func TestRepeatedRequestHeaders(t *testing.T) {
	cases := []struct {
		name   string
		values []string
		first  string
		all    []string
	}{
		{"keep the values in the order received", []string{"first", "second"}, "first", []string{"first", "second"}},
		{"skip empty values before the first one", []string{"", "", "second", "third"}, "second", []string{"second", "third"}},
		{"keep an empty header", []string{""}, "", []string{""}},
		{"split each value by semicolon", []string{"a;b", "c"}, "a;b", []string{"a", "b", "c"}},
		{"keep a single value", []string{"only"}, "only", []string{"only"}},
	}

	for _, tc := range cases {
		t.Run("Should "+tc.name, func(t *testing.T) {
			var header, headers []string
			app := fiber.New()
			app.Get("/headers", func(c fiber.Ctx) error {
				ctx := newFiberWebContext(c)
				header, headers = ctx.RequestHeader("Authorization"), ctx.RequestHeaders()["Authorization"]
				return nil
			})

			req := newTestRequest(t, http.MethodGet, "/headers")
			req.Header["Authorization"] = tc.values
			resp, err := app.Test(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			assert.Equal(t, []string{tc.first}, header)
			assert.Equal(t, tc.all, headers)
		})
	}
}
