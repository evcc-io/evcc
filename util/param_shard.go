package util

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"iter"
	"reflect"
	"strings"
	"sync"

	"github.com/evcc-io/evcc/api"
	"github.com/fatih/structs"
)

// Sharder splits data into chunks, omitting unmodified chunks
type Sharder interface {
	ModifiedShards() iter.Seq2[string, any]
	AllShards() iter.Seq2[string, any]
}

type Shard struct {
	Key   string
	Value any
}

type sharderImpl struct {
	prefix string
	struc  any
}

// shared shard cache
var (
	shardCache = make(map[string][32]byte)
	shardMu    sync.Mutex
)

func (s *sharderImpl) MarshalJSON() ([]byte, error) {
	return json.Marshal(s.struc)
}

func (s *sharderImpl) AllShards() iter.Seq2[string, any] {
	return s.shards(false)
}

func (s *sharderImpl) ModifiedShards() iter.Seq2[string, any] {
	return s.shards(true)
}

func (s *sharderImpl) shards(useCache bool) iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		if useCache {
			shardMu.Lock()
			defer shardMu.Unlock()
		}

		s.walk("", s.struc, useCache, yield)
	}
}

// walk yields the leaf fields, nested structs are split into dotted keys
func (s *sharderImpl) walk(prefix string, struc any, useCache bool, yield func(string, any) bool) bool {
	for _, f := range structs.Fields(struc) {
		if f.Tag("json") == "-" {
			continue
		}

		key := prefix + jsonKey(f)
		val := f.Value()

		if nested(val) {
			if useCache {
				// a nil cached before must be resent once the struct is gone again
				delete(shardCache, s.prefix+key)
			}
			if !s.walk(key+".", val, useCache, yield) {
				return false
			}
			continue
		}

		if useCache {
			if s.skipCachedShard(key, val) {
				continue
			}
			if isNilPointer(val) {
				// children must be resent once the struct returns
				s.clearCachedShards(key + ".")
			}
		}

		if !yield(key, val) {
			return false
		}
	}

	return true
}

// nested returns true for (non-nil pointers to) structs that are split into shards
func nested(val any) bool {
	if isNilPointer(val) || !structs.IsStruct(val) {
		return false
	}
	// custom encodings stay a single shard, also with pointer receivers
	t := reflect.TypeOf(val)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if reflect.PointerTo(t).Implements(reflect.TypeFor[json.Marshaler]()) {
		return false
	}
	return len(structs.Fields(val)) > 0
}

func isNilPointer(val any) bool {
	rv := reflect.ValueOf(val)
	return rv.Kind() == reflect.Pointer && rv.IsNil()
}

func (s *sharderImpl) clearCachedShards(prefix string) {
	for k := range shardCache {
		if strings.HasPrefix(k, s.prefix+prefix) {
			delete(shardCache, k)
		}
	}
}

func jsonKey(f *structs.Field) string {
	key := f.Name()
	if t := f.Tag("json"); t != "" {
		if n, _, _ := strings.Cut(t, ","); n != "" {
			key = n
		}
	}
	return key
}

func (s *sharderImpl) skipCachedShard(key string, value any) bool {
	// Use JSON for stable hashing (fmt.Append includes pointer addresses)
	b, err := json.Marshal(value)
	if err != nil {
		// Fallback to fmt.Append if JSON fails
		b = fmt.Append(nil, value)
	}

	hash := sha256.Sum256(b)
	cacheKey := s.prefix + key

	if cached, ok := shardCache[cacheKey]; ok && hash == cached {
		return true
	}

	shardCache[cacheKey] = hash
	return false
}

var _ api.StructMarshaler = (*sharderImpl)(nil)

func (s *sharderImpl) MarshalStruct() (any, error) {
	return s.struc, nil
}

var _ Sharder = (*sharderImpl)(nil)

// NewSharder creates a Sharder that splits structs into sub-structs for space-efficient socket publishing
// Passing anything else than a struct will panic
func NewSharder(prefix string, struc any) Sharder {
	return &sharderImpl{prefix, struc}
}
