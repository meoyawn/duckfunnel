package warehouse

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"time"

	"github.com/duckdb/duckdb-go/v2"
	"github.com/google/uuid"
)

const (
	// MaxQueryRows is the most rows an agent's query answers.
	MaxQueryRows   = 1000
	maxQueryBytes  = 512 << 10
	queryMemory    = "256MB"
	uuidBytes      = 16
	maxSafeInteger = 1 << 53
)

// QueryAnswer is what a query found.
type QueryAnswer struct {
	Columns []string `json:"columns"`
	Types   []string `json:"types"`
	Rows    [][]any  `json:"rows"`
	// Truncated means there were more rows than are here.
	Truncated bool   `json:"truncated"`
	Error     string `json:"error,omitempty"`
}

// RunQuery runs one agent's SQL on a snapshot and writes the answer as JSON.
//
// It belongs in a process of its own, which holds nothing else: the SQL may be anything.
func RunQuery(ctx context.Context, path, query string, output io.Writer) error {
	answer, err := runQuery(ctx, path, query)
	if err != nil {
		answer = &QueryAnswer{Error: err.Error()}
	}
	return json.NewEncoder(output).Encode(answer)
}

func runQuery(ctx context.Context, path, query string) (*QueryAnswer, error) {
	connector, err := duckdb.NewConnector(path+"?access_mode=read_only&enable_external_access=false&threads=1"+
		"&memory_limit="+queryMemory+"&max_temp_directory_size=0KiB&autoinstall_known_extensions=false"+
		"&autoload_known_extensions=false", nil)
	if err != nil {
		return nil, fmt.Errorf("open snapshot: %w", err)
	}
	db := sql.OpenDB(connector)
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	defer conn.Close()
	for _, setting := range []string{inUTC, "SET lock_configuration = true"} {
		if _, err := conn.ExecContext(ctx, setting); err != nil {
			return nil, fmt.Errorf("%s: %w", setting, err)
		}
	}
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return nil, plain(err)
	}
	defer rows.Close()
	return readAnswer(rows)
}

func readAnswer(rows *sql.Rows) (*QueryAnswer, error) {
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, fmt.Errorf("columns: %w", err)
	}
	answer := &QueryAnswer{Columns: []string{}, Types: []string{}, Rows: [][]any{}}
	for _, each := range types {
		answer.Columns, answer.Types = append(answer.Columns, each.Name()), append(answer.Types, each.DatabaseTypeName())
	}
	size := 0
	for rows.Next() {
		values, into := make([]any, len(types)), make([]any, len(types))
		for i := range values {
			into[i] = &values[i]
		}
		if err := rows.Scan(into...); err != nil {
			return nil, plain(err)
		}
		for i, value := range values {
			values[i] = readable(value, types[i].DatabaseTypeName())
		}
		line, err := json.Marshal(values)
		if err != nil {
			return nil, fmt.Errorf("a value cannot be shown: %w", err)
		}
		size += len(line)
		if len(answer.Rows) == MaxQueryRows || size > maxQueryBytes {
			answer.Truncated = true
			return answer, nil
		}
		answer.Rows = append(answer.Rows, values)
	}
	if err := rows.Err(); err != nil {
		return nil, plain(err)
	}
	return answer, nil
}

// readable turns a DuckDB value into one JSON can hold.
func readable(value any, kind string) any {
	switch each := value.(type) {
	case time.Time:
		return moment(each, kind)
	case []byte:
		return binary(each, kind)
	case float64:
		return finite(each)
	case *big.Int:
		return whole(each)
	case duckdb.Decimal:
		return each.Float64()
	case duckdb.Interval:
		return fmt.Sprintf("%d months %d days %d µs", each.Months, each.Days, each.Micros)
	default:
		return nested(each)
	}
}

func moment(at time.Time, kind string) string {
	if kind == "DATE" {
		return at.Format(dateFormat)
	}
	return at.UTC().Format(time.RFC3339Nano)
}

func binary(bytes []byte, kind string) string {
	if kind == "UUID" && len(bytes) == uuidBytes {
		return uuid.UUID(bytes).String()
	}
	return hex.EncodeToString(bytes)
}

func finite(number float64) any {
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return strconv.FormatFloat(number, 'g', -1, 64)
	}
	return number
}

// whole keeps a number that JSON readers would round as text.
func whole(number *big.Int) any {
	if number.IsInt64() && number.Int64() < maxSafeInteger && number.Int64() > -maxSafeInteger {
		return number.Int64()
	}
	return number.String()
}

// nested shows lists and structs as JSON when it can, and as text when it cannot.
func nested(value any) any {
	if _, err := json.Marshal(value); err != nil {
		return fmt.Sprint(value)
	}
	return value
}

func plain(err error) error {
	if known, ok := errors.AsType[*duckdb.Error](err); ok {
		return errors.New(known.Msg)
	}
	return err
}
