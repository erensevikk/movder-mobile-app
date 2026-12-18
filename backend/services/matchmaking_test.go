package services

import (
	"errors"
	"sync"
	"testing"
)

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

func TestConcurrentCandidateClaim(t *testing.T) {
	member := candidateMember(MatchRequest{UserID: "a", Timestamp: 42})
	var set sync.Map
	set.Store(member, true)
	remove := func(key string) (int64, error) {
		if _, ok := set.LoadAndDelete(key); ok {
			return 1, nil
		}
		return 0, nil
	}
	start := make(chan struct{})
	results := make(chan bool, 2)
	for range 2 {
		go func() {
			<-start
			won, err := claimCandidate(member, remove)
			if err != nil {
				t.Error(err)
			}
			results <- won
		}()
	}
	close(start)
	if (<-results) == (<-results) {
		t.Fatal("Tam bir arama kazanmalı")
	}
	won, err := claimCandidate(member, func(string) (int64, error) { return 1, errors.New("Redis") })
	if won || err == nil {
		t.Fatal("Redis hatası eşleşme üretmemeli")
	}
}
