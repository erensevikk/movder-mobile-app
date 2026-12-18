package services

import "testing"

func TestCandidateMembers(t *testing.T) {
	req := MatchRequest{UserID: "a", Timestamp: 10, MovieName: "film:1"}
	first := candidateMember(req)
	req.Timestamp++
	next := candidateMember(req)
	if first == next || first[:2] != "a:" {
		t.Fatal(first, next)
	}
	all := []string{first, "ab:{}", next, "b:{}", "a"}
	got := candidateMembers(all, "a")
	if len(got) != 2 || got[0] != first || got[1] != next {
		t.Fatal(got)
	}
	if len(candidateMembers(all, "c")) != 0 {
		t.Fatal("ilgilisiz aday")
	}
}
