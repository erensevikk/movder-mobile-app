package config

import (
	"sync"
	"testing"
)

func TestWorkerRecovery(t *testing.T) {
	p := NewWorkerPool(1, 2)
	ran := false
	if !p.Submit(func(any) { panic("test") }, nil) || !p.Submit(func(any) { ran = true }, nil) {
		t.Fatal("Görev reddedildi")
	}
	p.Close()
	if !ran {
		t.Fatal("Panic sonrası işçi sonraki görevi işlemedi")
	}
}

func TestWorkerClose(t *testing.T) {
	p := NewWorkerPool(2, 32)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			p.Submit(func(any) {}, nil)
		}()
	}
	close(start)
	p.Close()
	wg.Wait()
	if p.Submit(func(any) {}, nil) {
		t.Fatal("Kapanmış havuz görev kabul etti")
	}
}

func TestReceiptPoolLifecycle(t *testing.T) {
	old := ReadReceiptPool
	defer func() { ReadReceiptPool = old }()
	InitWorkerPools()
	ran := false
	if !ReadReceiptPool.Submit(func(any) { ran = true }, nil) {
		t.Fatal("Görev alınmadı")
	}
	CloseWorkerPools()
	if !ran || ReadReceiptPool.Submit(func(any) {}, nil) {
		t.Fatal("Okundu havuzu kapatılamadı")
	}
}
