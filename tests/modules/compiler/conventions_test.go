package compiler_test

import (
	"encoding/json"
	"testing"

	"nightwatch/internal/modules/compiler"
)

func TestConventionsFixWhatTheDeskNeverMeans(t *testing.T) {
	const tail = `,"decision":"HOLD","reason":"NONE","freeze":false,"stop":true}`
	cases := []struct{ name, text, when, want string }{
		{"other than is neq", `the place is something other than "Dhaka"`, `["not",["event.geo","eq","Dhaka"]]`, `{"fact":"event.geo","op":"neq","value":"Dhaka"}`},
		{"none of is not_in", `the country is none of these: "BD"`, `["not",["event.merchant.country","in",["BD"]]]`, `{"fact":"event.merchant.country","op":"not_in","value":["BD"]}`},
		{"a real not stays", `it is not the case that the place is "Dhaka"`, `["not",["event.geo","eq","Dhaka"]]`, `{"not":{"fact":"event.geo","op":"eq","value":"Dhaka"}}`},
		{"missing or null", `the memo is missing or null`, `["event.memo","eq",null]`, `{"fact":"event.memo","op":"is_missing","value":null}`},
		{"operator written first", `the amount is 5 or more`, `["gte","event.amount",5]`, `{"fact":"event.amount","op":"gte","value":5}`},
		{"one bracket too many", `the place is "a]" or "b"`, `["any",["event.geo","eq","a]"],["event.geo","eq","b"]]]`, `{"any":[{"fact":"event.geo","op":"eq","value":"a]"},{"fact":"event.geo","op":"eq","value":"b"}]}`},
		{"one bracket too few", `the place is "a" or "b"`, `["any",["event.geo","eq","a"],["event.geo","eq","b"]`, `{"any":[{"fact":"event.geo","op":"eq","value":"a"},{"fact":"event.geo","op":"eq","value":"b"}]}`},
		{"empty group", `any of an empty list of conditions`, `["any"]`, `{"any":[]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := compiler.ParseTranslations(`{"when":`+tc.when+tail, []string{tc.text})
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(got[tc.text].When)
			if string(b) != tc.want {
				t.Fatalf("got %s, want %s", b, tc.want)
			}
		})
	}
}
