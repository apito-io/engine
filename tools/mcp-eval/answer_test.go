package main

import "testing"

func TestAnswerCheckNormalizes(t *testing.T) {
	c := Check{Type: "answer", Values: []string{"3000", "ORD-1003", "Alice"}, Absent: []string{"Bilal"}}
	for _, a := range []string{
		"Order ORD\u20111003 totals **$3,000** and was placed by **Alice Rahman**.",
		"ORD-1003: total 3 000 BDT, customer alice rahman",
		"ORD-1003 total 3000 (Alice)",
	} {
		if msg := answerCheck(c, a); msg != "" {
			t.Errorf("%q: %s", a, msg)
		}
	}
	if answerCheck(c, "ORD-1003 total 300, Alice") == "" {
		t.Error("300 accepted as 3000")
	}
	if answerCheck(c, "ORD-1003 3000 Alice and Bilal") == "" {
		t.Error("absent value not caught")
	}
	d := Check{Type: "answer", Absent: []string{"Bilal"}, Unless: []string{"Chittagong"}}
	if answerCheck(d, "Alice and Chen.\n(Bilal Khan lives in Chittagong.)") != "" {
		t.Error("correct aside rejected")
	}
	if answerCheck(d, "Alice, Chen and Bilal live in Dhaka.") == "" {
		t.Error("wrong inclusion accepted")
	}
}
