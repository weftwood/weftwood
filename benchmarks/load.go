package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"
)

const connections = 32

// send asks for the page on n connections, one request at a time on each, and
// returns how long the answers took, fastest first. It speaks HTTP itself
// because http.Client takes longer than some of the servers.
func send(addr string, n int, load time.Duration) (times []time.Duration, took time.Duration, err error) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	start := time.Now()
	for range n {
		wg.Go(func() {
			got, e := sendOne(addr, start.Add(load))
			mu.Lock()
			defer mu.Unlock()
			times = append(times, got...)
			if e != nil {
				err = e
			}
		})
	}
	wg.Wait()
	took = time.Since(start)
	slices.Sort(times)
	if err == nil && len(times) == 0 {
		err = fmt.Errorf("no answer in %v", load)
	}
	return times, took, err
}

func sendOne(addr string, end time.Time) (times []time.Duration, err error) {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := conn.SetDeadline(end.Add(10 * time.Second)); err != nil {
		return nil, err
	}
	request := []byte("GET / HTTP/1.1\r\nHost: " + addr + "\r\nAccept: text/html\r\n\r\n")
	in := bufio.NewReaderSize(conn, 64<<10)
	for {
		start := time.Now()
		if !start.Before(end) {
			return times, nil
		}
		if _, err := conn.Write(request); err != nil {
			return nil, err
		}
		res, err := http.ReadResponse(in, nil)
		if err != nil {
			return nil, err
		}
		size, err := io.Copy(io.Discard, res.Body)
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK || size < 5000 {
			return nil, fmt.Errorf("answer %s with %d bytes", res.Status, size)
		}
		times = append(times, time.Since(start))
	}
}

func freePort() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	_, port, err := net.SplitHostPort(l.Addr().String())
	return port, err
}
