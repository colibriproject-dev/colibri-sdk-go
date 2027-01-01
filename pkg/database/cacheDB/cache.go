package cacheDB

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/config"
	"github.com/colibriproject-dev/colibri-sdk-go/pkg/base/security"
)

const (
	errRedisNil   string = "redis: nil"
	errRedisMoved string = "MOVED"

	// statusPrefix starts an entry whose status is not 200, followed by the status, a line break
	// and the JSON. No JSON starts like this, so it is never confused with an entry without status.
	statusPrefix string = "colibri:status="
)

// ErrScopeWithoutIdentity is returned by a cache created with PerTenant or PerUser when the
// context does not identify the tenant or user. The cache is neither read nor changed.
var ErrScopeWithoutIdentity = errors.New("cache scope without the tenant or user in the context")

// ErrRequestRequired is returned by a cache created with PerRequest when the operation does not
// identify the request, see WithRequest. The cache is neither read nor changed.
var ErrRequestRequired = errors.New("cache per request without the request")

// scope defines who shares an entry of the cache.
type scope uint8

const (
	scopeShared scope = iota
	scopeTenant
	scopeUser
)

// Cache struct
type Cache[T any] struct {
	name       string
	ttl        time.Duration
	scope      scope
	perRequest bool
	request    string // hash of the request, empty until WithRequest
}

// NewCache creates a new pointer to Cache struct.
//
// Parameters:
// - name: a string representing the name of the cache.
// - ttl: a time.Duration representing the time to live for the cache items.
// Returns a pointer to Cache[T]. Its entry is shared by all tenants and users, see PerTenant and
// PerUser to separate them, and by all requests, see PerRequest.
func NewCache[T any](name string, ttl time.Duration) *Cache[T] {
	return &Cache[T]{name: name, ttl: ttl}
}

// PerTenant returns a copy of the cache with one entry for each tenant.
//
// The tenant comes from the security.AuthenticationContext in the context of each operation,
// Del included, which removes only the entry of that tenant. Without a tenant, the operations
// return ErrScopeWithoutIdentity.
func (c *Cache[T]) PerTenant() *Cache[T] {
	return c.withScope(scopeTenant)
}

// PerUser returns a copy of the cache with one entry for each user of each tenant.
//
// It works like PerTenant, but it is the user that is required: users without a tenant have
// entries of their own.
func (c *Cache[T]) PerUser() *Cache[T] {
	return c.withScope(scopeUser)
}

func (c *Cache[T]) withScope(scope scope) *Cache[T] {
	scoped := *c
	scoped.scope = scope

	return &scoped
}

// PerRequest returns a copy of the cache with one entry for each request, so that it can be used
// for several of them. It can be combined with PerTenant and PerUser.
//
// The REST client identifies the request by itself, and restclient.Request.DelCache removes its
// entry. In direct use, choose the entry with WithRequest: without it, the operations return
// ErrRequestRequired. A sqlDB cached query does not identify itself, so it never uses this cache.
func (c *Cache[T]) PerRequest() *Cache[T] {
	separated := *c
	separated.perRequest = true

	return &separated
}

// IsPerRequest tells whether the cache has one entry for each request.
func (c *Cache[T]) IsPerRequest() bool {
	return c.perRequest
}

// WithRequest returns a copy of the cache, PerRequest included, for the entry of one request.
//
// parts: everything that identifies the request, in a fixed order. Only their hash is in the
// key, so they are not readable in the cache database. Without any part, the request is missing.
func (c *Cache[T]) WithRequest(parts ...string) *Cache[T] {
	identified := c.PerRequest()
	identified.request = hashParts(parts)

	return identified
}

// hashParts returns the SHA-256 of the parts, or an empty string if there are none. Each part is
// preceded by its length, so that moving text from one to another changes the hash.
func hashParts(parts []string) string {
	if len(parts) == 0 {
		return ""
	}

	hash := sha256.New()
	for _, part := range parts {
		_, _ = fmt.Fprintf(hash, "%d:%s", len(part), part)
	}

	return fmt.Sprintf("%x", hash.Sum(nil))
}

// Many retrieves multiple items of type T from the cache.
//
// ctx: The context for the cache operation.
// Returns a slice of retrieved items of type T and an error.
func (c *Cache[T]) Many(ctx context.Context) ([]T, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}

	result, err := c.get(ctx)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, nil
	}

	_, result, err = splitStatus(result)
	if err != nil {
		return nil, err
	}

	list := make([]T, 0)
	if err = json.Unmarshal(result, &list); err != nil {
		return nil, err
	}

	return list, nil
}

// One retrieves a single item of type T from the cache.
//
// ctx: The context for the cache operation.
// Returns a pointer to the retrieved item of type T and an error.
func (c *Cache[T]) One(ctx context.Context) (*T, error) {
	model, _, err := c.OneWithStatus(ctx)
	return model, err
}

// OneWithStatus retrieves a single item of type T from the cache and the HTTP status stored with it.
//
// ctx: The context for the cache operation.
// Returns a pointer to the retrieved item of type T, its status and an error. The status is 200 if
// the item was stored without one, by Set or by a version before v0.3.0, and 0 if there is no item.
func (c *Cache[T]) OneWithStatus(ctx context.Context) (*T, int, error) {
	if err := c.validate(); err != nil {
		return nil, 0, err
	}

	result, err := c.get(ctx)
	if err != nil || result == nil {
		return nil, 0, err
	}

	statusCode, result, err := splitStatus(result)
	if err != nil {
		return nil, 0, err
	}

	model := new(T)
	if err = json.Unmarshal(result, &model); err != nil {
		return nil, 0, err
	}
	if model == nil { // the JSON is null
		return nil, 0, nil
	}

	return model, statusCode, nil
}

// Set save data in cacheDB.
//
// ctx: The context for the cache operation.
// data: The data to be saved in the cache.
// Returns an error.
func (c *Cache[T]) Set(ctx context.Context, data any) error {
	return c.SetWithStatus(ctx, data, http.StatusOK)
}

// SetWithStatus save data in cacheDB with the HTTP status of the response it came from.
//
// With status 200, the entry is the same of Set: only the JSON of the data. With any other, the
// status comes before the JSON, which matters only to who reads the cache database directly.
//
// ctx: The context for the cache operation.
// data: The data to be saved in the cache.
// statusCode: The status returned by OneWithStatus.
// Returns an error.
func (c *Cache[T]) SetWithStatus(ctx context.Context, data any, statusCode int) error {
	if err := c.validate(); err != nil {
		return err
	}

	jsonData, err := json.Marshal(data)
	if err != nil {
		return err
	}

	if statusCode != http.StatusOK {
		if !isValidStatus(statusCode) {
			return fmt.Errorf("invalid status to store in the cache: %d", statusCode)
		}
		jsonData = append(fmt.Appendf(nil, "%s%d\n", statusPrefix, statusCode), jsonData...)
	}

	return c.set(ctx, jsonData)
}

// splitStatus separates the status of an entry from its JSON. An entry without status has 200.
func splitStatus(entry []byte) (statusCode int, jsonData []byte, err error) {
	rest, found := bytes.CutPrefix(entry, []byte(statusPrefix))
	if !found {
		return http.StatusOK, entry, nil
	}

	status, jsonData, _ := bytes.Cut(rest, []byte("\n"))
	statusCode, err = strconv.Atoi(string(status))
	if err != nil || !isValidStatus(statusCode) {
		return 0, nil, errors.New("cache entry with an invalid status")
	}

	return statusCode, jsonData, nil
}

func isValidStatus(statusCode int) bool {
	return statusCode >= 100 && statusCode <= 599
}

// Del delete data in cachedDB.
//
// It always tries to reach the cache database, even when the other operations return
// ErrUnavailable. If it fails, the entry may still be there, to be found until its TTL ends.
//
// ctx: The context for the cache operation.
// Returns an error.
func (c *Cache[T]) Del(ctx context.Context) error {
	if err := c.validate(); err != nil {
		return err
	}

	return c.del(ctx)
}

// validate checks if the cache is initialized and has a name.
//
// No parameters.
// Returns an error.
func (c *Cache[T]) validate() error {
	if instance == nil {
		return errors.New("cache not initialized")
	}

	if c.name == "" {
		return errors.New("cache without name")
	}

	return nil
}

// getNamePrefixed returns a string with the prefixed name using the application name and cache name.
//
// No parameters.
// Returns a string.
func (c *Cache[T]) getNamePrefixed() string {
	return fmt.Sprintf("%s::%s", config.APP_NAME, c.name)
}

// getKey returns the key of the entry, which includes the tenant and user required by the scope
// and the hash of the request, if the cache is per request.
//
// Returns ErrScopeWithoutIdentity or ErrRequestRequired if any of them is missing.
func (c *Cache[T]) getKey(ctx context.Context) (string, error) {
	key, err := c.getScopedKey(ctx)
	if err != nil || !c.perRequest {
		return key, err
	}

	if c.request == "" {
		return "", ErrRequestRequired
	}

	return fmt.Sprintf("%s::request:%s", key, c.request), nil
}

// getScopedKey returns the key with the tenant and user required by the scope.
//
// The ids are escaped, so that they cannot contain the separator and different tenants and users
// never have the same key.
// Returns ErrScopeWithoutIdentity if the context does not have the id that the scope requires.
func (c *Cache[T]) getScopedKey(ctx context.Context) (string, error) {
	if c.scope == scopeShared {
		return c.getNamePrefixed(), nil
	}

	authCtx := security.GetAuthenticationContext(ctx)
	if authCtx == nil {
		return "", ErrScopeWithoutIdentity
	}

	tenantID, userID := authCtx.GetTenantID(), authCtx.GetUserID()
	key := fmt.Sprintf("%s::tenant:%s", c.getNamePrefixed(), url.QueryEscape(tenantID))

	switch {
	case c.scope == scopeTenant && tenantID != "":
		return key, nil
	case c.scope == scopeUser && userID != "":
		return fmt.Sprintf("%s::user:%s", key, url.QueryEscape(userID)), nil
	default:
		return "", ErrScopeWithoutIdentity
	}
}

// isErrRedisMoved checks if the error contains the string "MOVED".
//
// Parameter:
// - err: The error to check.
// Return type: bool
func (c *Cache[T]) isErrRedisMoved(err error) bool {
	return strings.Contains(err.Error(), errRedisMoved)
}

// reconnectInstanceAfterError updates the address of the instance based on the last element of the error message.
//
// Parameter:
// - err: The error that triggered the reconnection.
func (c *Cache[T]) reconnectInstanceAfterError(err error) {
	movedSetInfo := strings.Split(err.Error(), " ")
	instance.Options().Addr = movedSetInfo[len(movedSetInfo)-1]
}

// get retrieves data from the cache and handles errors including redis MOVED error.
//
// ctx: The context for the cache operation.
// Returns a byte slice and an error.
func (c *Cache[T]) get(ctx context.Context) ([]byte, error) {
	key, err := c.getKey(ctx)
	if err != nil {
		return nil, err
	}

	for {
		var result []byte
		err := availability.run(ctx, func() (err error) {
			result, err = instance.Get(ctx, key).Bytes()
			return err
		})
		if err != nil {
			if err.Error() == errRedisNil {
				return nil, nil
			} else if c.isErrRedisMoved(err) {
				c.reconnectInstanceAfterError(err)
				continue
			} else {
				return nil, err
			}
		}
		return result, nil
	}
}

// set saves data in the cacheDB.
//
// ctx: The context for the cache operation.
// data: The data to be saved in the cache.
// Returns an error.
func (c *Cache[T]) set(ctx context.Context, data []byte) error {
	key, err := c.getKey(ctx)
	if err != nil {
		return err
	}

	for {
		err := availability.run(ctx, func() error {
			return instance.Set(ctx, key, data, c.ttl).Err()
		})
		if err != nil {
			if c.isErrRedisMoved(err) {
				c.reconnectInstanceAfterError(err)
				continue
			} else {
				return err
			}
		}
		return nil
	}
}

// del deletes data in cachedDB.
//
// ctx: The context for the cache operation.
// Returns an error.
func (c *Cache[T]) del(ctx context.Context) error {
	key, err := c.getKey(ctx)
	if err != nil {
		return err
	}

	for {
		err := instance.Del(ctx, key).Err()
		if err != nil {
			if c.isErrRedisMoved(err) {
				c.reconnectInstanceAfterError(err)
				continue
			} else {
				return err
			}
		}
		return nil
	}
}
