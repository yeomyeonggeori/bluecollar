package loop

import (
	"reflect"
	"testing"
	"time"
)

func TestEveryFieldBothRequestsNameIsCarriedFromTheTurnRequest(t *testing.T) {
	turnRequest := AgentTurnRequest{}
	fillEveryField(reflect.ValueOf(&turnRequest).Elem())

	carried := reflect.ValueOf(agentRequestFromTurnRequest(turnRequest))
	turnRequestType := reflect.TypeOf(turnRequest)
	for index := 0; index < carried.NumField(); index++ {
		field := carried.Type().Field(index)
		if _, isShared := turnRequestType.FieldByName(field.Name); !isShared {
			continue
		}
		if carried.Field(index).IsZero() {
			t.Errorf("%s is named by both requests and dropped between them; whatever the host put in it never reaches the turn", field.Name)
		}
	}
}

func fillEveryField(value reflect.Value) {
	switch value.Kind() {
	case reflect.String:
		value.SetString("x")
	case reflect.Bool:
		value.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		value.SetUint(1)
	case reflect.Float32, reflect.Float64:
		value.SetFloat(1)
	case reflect.Slice:
		value.Set(reflect.MakeSlice(value.Type(), 1, 1))
		fillEveryField(value.Index(0))
	case reflect.Map:
		value.Set(reflect.MakeMap(value.Type()))
	case reflect.Pointer:
		value.Set(reflect.New(value.Type().Elem()))
	case reflect.Func:
		value.Set(reflect.MakeFunc(value.Type(), func([]reflect.Value) []reflect.Value { return zeroResultsOf(value.Type()) }))
	case reflect.Struct:
		fillStruct(value)
	}
}

func fillStruct(value reflect.Value) {
	if value.Type() == reflect.TypeOf(time.Time{}) {
		value.Set(reflect.ValueOf(time.Unix(1, 0)))
		return
	}
	for index := 0; index < value.NumField(); index++ {
		if value.Type().Field(index).IsExported() {
			fillEveryField(value.Field(index))
		}
	}
}

func zeroResultsOf(functionType reflect.Type) []reflect.Value {
	results := make([]reflect.Value, functionType.NumOut())
	for index := range results {
		results[index] = reflect.Zero(functionType.Out(index))
	}
	return results
}
