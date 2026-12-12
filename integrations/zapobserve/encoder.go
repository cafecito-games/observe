// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package zapobserve

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap/zapcore"

	observe "github.com/cafecito-games/observe/sdk/go"
)

var (
	errMarshalContext = errors.New("cannot marshal context.Context")
	errNilMarshaler   = errors.New("nil marshaler")
)

// objectEncoder implements [zapcore.ObjectEncoder] by flattening structured
// fields into an [observe.Attributes] map using dotted namespace paths.
type objectEncoder struct {
	attributes observe.Attributes
	namespace  []string
}

var _ zapcore.ObjectEncoder = (*objectEncoder)(nil)

func (e *objectEncoder) qualify(key string) string {
	if len(e.namespace) == 0 {
		return key
	}
	if key == "" {
		return strings.Join(e.namespace, ".")
	}
	return strings.Join(e.namespace, ".") + "." + key
}

func (e *objectEncoder) set(key string, value any) {
	e.attributes[e.qualify(key)] = value
}

func (e *objectEncoder) OpenNamespace(key string) {
	if key == "" {
		return
	}
	e.namespace = append(e.namespace, key)
}

func (e *objectEncoder) AddArray(key string, marshaler zapcore.ArrayMarshaler) (retErr error) {
	if marshaler == nil {
		return errNilMarshaler
	}
	encoder := &arrayEncoder{elements: make([]any, 0)}
	if err := callArrayMarshaler(marshaler, encoder); err != nil {
		return err
	}
	encoded, err := json.Marshal(encoder.elements)
	if err != nil {
		return err
	}
	e.set(key, string(encoded))
	return nil
}

func (e *objectEncoder) AddObject(key string, marshaler zapcore.ObjectMarshaler) error {
	if marshaler == nil {
		return errNilMarshaler
	}
	childNamespace := slices.Clone(e.namespace)
	if key != "" {
		childNamespace = append(childNamespace, key)
	}
	child := &objectEncoder{
		attributes: e.attributes,
		namespace:  childNamespace,
	}
	return callObjectMarshaler(marshaler, child)
}

func (e *objectEncoder) AddBinary(key string, value []byte) {
	e.set(key, base64.StdEncoding.EncodeToString(value))
}

func (e *objectEncoder) AddByteString(key string, value []byte) {
	e.set(key, string(value))
}

func (e *objectEncoder) AddBool(key string, value bool) {
	e.set(key, value)
}

func (e *objectEncoder) AddComplex128(key string, value complex128) {
	e.set(key, strconv.FormatComplex(value, 'g', -1, 128))
}

func (e *objectEncoder) AddComplex64(key string, value complex64) {
	e.set(key, strconv.FormatComplex(complex128(value), 'g', -1, 64))
}

func (e *objectEncoder) AddDuration(key string, value time.Duration) {
	e.set(key, value.String())
}

func (e *objectEncoder) AddFloat64(key string, value float64) {
	e.set(key, float64Scalar(value))
}

func (e *objectEncoder) AddFloat32(key string, value float32) {
	e.set(key, float32Scalar(value))
}

func (e *objectEncoder) AddInt(key string, value int) {
	e.set(key, int64(value))
}

func (e *objectEncoder) AddInt64(key string, value int64) {
	e.set(key, value)
}

func (e *objectEncoder) AddInt32(key string, value int32) {
	e.set(key, int64(value))
}

func (e *objectEncoder) AddInt16(key string, value int16) {
	e.set(key, int64(value))
}

func (e *objectEncoder) AddInt8(key string, value int8) {
	e.set(key, int64(value))
}

func (e *objectEncoder) AddString(key string, value string) {
	e.set(key, value)
}

func (e *objectEncoder) AddTime(key string, value time.Time) {
	e.set(key, value.UTC().Format(time.RFC3339Nano))
}

func (e *objectEncoder) AddUint(key string, value uint) {
	e.set(key, uint64Scalar(uint64(value)))
}

func (e *objectEncoder) AddUint64(key string, value uint64) {
	e.set(key, uint64Scalar(value))
}

func (e *objectEncoder) AddUint32(key string, value uint32) {
	e.set(key, int64(value))
}

func (e *objectEncoder) AddUint16(key string, value uint16) {
	e.set(key, int64(value))
}

func (e *objectEncoder) AddUint8(key string, value uint8) {
	e.set(key, int64(value))
}

func (e *objectEncoder) AddUintptr(key string, value uintptr) {
	e.set(key, uint64Scalar(uint64(value)))
}

func (e *objectEncoder) AddReflected(key string, value any) error {
	encoded, err := marshalReflected(value)
	if err != nil {
		return err
	}
	e.set(key, string(encoded))
	return nil
}

// arrayEncoder implements [zapcore.ArrayEncoder] by collecting elements for
// compact JSON encoding.
type arrayEncoder struct {
	elements []any
}

var _ zapcore.ArrayEncoder = (*arrayEncoder)(nil)

func (a *arrayEncoder) AppendBool(value bool) {
	a.elements = append(a.elements, value)
}

func (a *arrayEncoder) AppendByteString(value []byte) {
	a.elements = append(a.elements, string(value))
}

func (a *arrayEncoder) AppendComplex128(value complex128) {
	a.elements = append(a.elements, strconv.FormatComplex(value, 'g', -1, 128))
}

func (a *arrayEncoder) AppendComplex64(value complex64) {
	a.elements = append(a.elements, strconv.FormatComplex(complex128(value), 'g', -1, 64))
}

func (a *arrayEncoder) AppendFloat64(value float64) {
	a.elements = append(a.elements, float64Scalar(value))
}

func (a *arrayEncoder) AppendFloat32(value float32) {
	a.elements = append(a.elements, float32Scalar(value))
}

func (a *arrayEncoder) AppendInt(value int) {
	a.elements = append(a.elements, int64(value))
}

func (a *arrayEncoder) AppendInt64(value int64) {
	a.elements = append(a.elements, value)
}

func (a *arrayEncoder) AppendInt32(value int32) {
	a.elements = append(a.elements, int64(value))
}

func (a *arrayEncoder) AppendInt16(value int16) {
	a.elements = append(a.elements, int64(value))
}

func (a *arrayEncoder) AppendInt8(value int8) {
	a.elements = append(a.elements, int64(value))
}

func (a *arrayEncoder) AppendString(value string) {
	a.elements = append(a.elements, value)
}

func (a *arrayEncoder) AppendUint(value uint) {
	a.elements = append(a.elements, uint64Scalar(uint64(value)))
}

func (a *arrayEncoder) AppendUint64(value uint64) {
	a.elements = append(a.elements, uint64Scalar(value))
}

func (a *arrayEncoder) AppendUint32(value uint32) {
	a.elements = append(a.elements, int64(value))
}

func (a *arrayEncoder) AppendUint16(value uint16) {
	a.elements = append(a.elements, int64(value))
}

func (a *arrayEncoder) AppendUint8(value uint8) {
	a.elements = append(a.elements, int64(value))
}

func (a *arrayEncoder) AppendUintptr(value uintptr) {
	a.elements = append(a.elements, uint64Scalar(uint64(value)))
}

func (a *arrayEncoder) AppendDuration(value time.Duration) {
	a.elements = append(a.elements, value.String())
}

func (a *arrayEncoder) AppendTime(value time.Time) {
	a.elements = append(a.elements, value.UTC().Format(time.RFC3339Nano))
}

func (a *arrayEncoder) AppendArray(marshaler zapcore.ArrayMarshaler) error {
	if marshaler == nil {
		return errNilMarshaler
	}
	nested := &arrayEncoder{elements: make([]any, 0)}
	if err := callArrayMarshaler(marshaler, nested); err != nil {
		return err
	}
	a.elements = append(a.elements, nested.elements)
	return nil
}

func (a *arrayEncoder) AppendObject(marshaler zapcore.ObjectMarshaler) error {
	if marshaler == nil {
		return errNilMarshaler
	}
	nested := &objectEncoder{attributes: make(observe.Attributes)}
	if err := callObjectMarshaler(marshaler, nested); err != nil {
		return err
	}
	a.elements = append(a.elements, map[string]any(nested.attributes))
	return nil
}

func (a *arrayEncoder) AppendReflected(value any) error {
	encoded, err := marshalReflected(value)
	if err != nil {
		return err
	}
	a.elements = append(a.elements, json.RawMessage(encoded))
	return nil
}

func uint64Scalar(value uint64) any {
	if value > math.MaxInt64 {
		return strconv.FormatUint(value, 10)
	}
	return int64(value)
}

func float64Scalar(value float64) any {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return strconv.FormatFloat(value, 'g', -1, 64)
	}
	return value
}

func float32Scalar(value float32) any {
	widened := float64(value)
	if math.IsNaN(widened) || math.IsInf(widened, 0) {
		return strconv.FormatFloat(widened, 'g', -1, 32)
	}
	return widened
}

func marshalReflected(value any) ([]byte, error) {
	if _, isContext := value.(context.Context); isContext {
		return nil, errMarshalContext
	}
	return json.Marshal(value)
}

func callObjectMarshaler(marshaler zapcore.ObjectMarshaler, encoder zapcore.ObjectEncoder) (retErr error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			retErr = fmt.Errorf("PANIC=%v", recovered)
		}
	}()
	return marshaler.MarshalLogObject(encoder)
}

func callArrayMarshaler(marshaler zapcore.ArrayMarshaler, encoder zapcore.ArrayEncoder) (retErr error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			retErr = fmt.Errorf("PANIC=%v", recovered)
		}
	}()
	return marshaler.MarshalLogArray(encoder)
}
