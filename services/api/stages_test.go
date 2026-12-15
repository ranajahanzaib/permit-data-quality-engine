package main

import (
	"net/http/httptest"
	"testing"
)

func TestRunStagesRejectsInvalidIdentifiers(t *testing.T) {
	for _, id := range []string{"", "invalid", "123e4567-e89b-12d3-a456-42661417400z"} {
		request := httptest.NewRequest("GET", "/v1/runs/"+id+"/stages", nil)
		request.SetPathValue("runID", id)
		response := httptest.NewRecorder()
		(&server{}).runStages(response, request)
		if response.Code != 400 {
			t.Errorf("%q: got %d", id, response.Code)
		}
	}
}
