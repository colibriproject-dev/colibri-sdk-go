// Package tests checks the packages that use a cache while its database is unavailable. It is
// separate because the failure would also affect the other tests of those packages.
package tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/internal/tcpproxy"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/config"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/monitoring"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/observer"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/test"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/database/cacheDB"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/database/sqlDB"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/web/restclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSourceAnswersWhileTheCacheIsUnavailable(t *testing.T) {
	test.InitializeCacheDBTest()
	test.InitializeSqlDBTest()
	observer.Initialize()
	monitoring.Initialize()
	proxy := tcpproxy.New(t, config.CACHE_URI)
	config.CACHE_URI = proxy.Addr()
	cacheDB.Initialize()
	sqlDB.Initialize()

	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, calls.Add(1))
	}))
	t.Cleanup(server.Close)
	request := restclient.Request[int64, any]{
		Ctx:        t.Context(),
		Client:     restclient.NewRestClient(&restclient.RestClientConfig{Name: "unavailable", BaseURL: server.URL, Timeout: 5}),
		HttpMethod: http.MethodGet,
		Cache:      cacheDB.NewCache[int64]("unavailable-rest", time.Minute),
	}
	queryCache := cacheDB.NewCache[int64]("unavailable-sql", time.Minute)
	query := func(value int64) *sqlDB.Query[int64] {
		return sqlDB.NewCachedQuery(t.Context(), queryCache, "SELECT $1::bigint", value)
	}

	require.EqualValues(t, http.StatusOK, request.Call().StatusCode())
	require.EqualValues(t, http.StatusNotModified, request.Call().StatusCode())

	proxy.Hang(t)
	for i := range int64(5) {
		start := time.Now()
		response := request.Call()
		require.NoError(t, response.Error())
		assert.Equal(t, http.StatusOK, response.StatusCode())
		assert.Equal(t, i+2, *response.SuccessBody())
		t.Logf("call %d: %v", i, time.Since(start))

		if i >= 2 { // each call reads and stores, so the third failure is in the second call
			one, err := query(i).One()
			require.NoError(t, err)
			assert.Equal(t, i, *one)
			many, err := query(i).Many()
			require.NoError(t, err)
			assert.Equal(t, []int64{i}, many)
			assert.Less(t, time.Since(start), 200*time.Millisecond)
		}
	}

	assert.Error(t, request.DelCache())
}
