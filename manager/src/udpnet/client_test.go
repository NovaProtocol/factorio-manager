package udpnet

import (
	"encoding/json"
	"net"
	"testing"
)

func TestChecksum(t *testing.T) {
	if checksum("abc") == 0 {
		t.Fatal("checksum should not be zero")
	}
}

func TestCallRejectsBadPort(t *testing.T) {
	if _, err := (Client{Port: 0}).Call("report"); err == nil {
		t.Fatal("expected an invalid port error")
	}
}

func TestCallReadsChunkedReply(t *testing.T) {
	server, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	port := server.LocalAddr().(*net.UDPAddr).Port
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 64*1024)
		n, from, err := server.ReadFromUDP(buf)
		if err != nil {
			return
		}
		var request struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(buf[:n], &request) != nil {
			return
		}
		body, _ := json.Marshal(map[string]any{
			"v": 1, "kind": "rpc_reply", "id": request.ID,
			"ok": true, "result": map[string]any{"items": []int{1, 2, 3}},
		})
		text := string(body)
		mid := len(text) / 2
		parts := []string{text[:mid], text[mid:]}
		total := len(text)
		sum := checksum(text)
		for index, part := range parts {
			msg, _ := json.Marshal(map[string]any{
				"v": 1, "kind": "udp_chunk", "id": request.ID,
				"part": index + 1, "parts": len(parts), "total": total,
				"checksum": sum, "data": part,
			})
			_, _ = server.WriteToUDP(msg, from)
		}
	}()

	reply, err := (Client{Port: port, Timeout: 2e9}).Call("report")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Items []int `json:"items"`
	}
	if err := json.Unmarshal(reply, &got); err != nil {
		t.Fatalf("unexpected reply %s: %v", reply, err)
	}
	if len(got.Items) != 3 {
		t.Fatalf("unexpected items: %#v", got.Items)
	}
	<-done
}
