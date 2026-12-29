package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	rows := make([]student, 5000)
	for i := range rows {
		id := fmt.Sprintf("UG2024%04d", i+1)
		rows[i] = student{ID: id, Email: id + "@campus.example.test", First: "Priya", Last: "Rao"}
	}
	campus := rows[:600]
	if err := validate(campus, rows); err != nil {
		t.Fatal(err)
	}
	if err := validate(campus, rows[:4999]); err == nil {
		t.Fatal("accepted a missing student")
	}
	grade, scale := 11.0, 10.0
	department := "Electronics"
	for name, change := range map[string]func([]student){
		"duplicate ID":        func(r []student) { r[700].ID = r[0].ID },
		"duplicate email":     func(r []student) { r[700].Email = strings.ToLower(r[0].Email) },
		"swapped identities":  func(r []student) { r[0].Email, r[1].Email = r[1].Email, r[0].Email },
		"invented department": func(r []student) { r[0].Department = &department },
		"incomplete grade":    func(r []student) { r[700].Scale = &scale },
		"out of range":        func(r []student) { r[700].Grade, r[700].Scale = &grade, &scale },
		"negative backlogs":   func(r []student) { r[700].Backlogs = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			copyRows := append([]student(nil), rows...)
			change(copyRows)
			if err := validate(campus, copyRows); err == nil {
				t.Fatal("accepted invalid fixture")
			}
		})
	}
}
