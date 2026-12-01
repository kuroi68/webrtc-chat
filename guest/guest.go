// SPDX-FileCopyrightText: 2026 The Pion community <https://pion.ly>
// SPDX-License-Identifier: MIT

// pion-to-pion is an example of two pion instances communicating directly!
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/pion/webrtc/v4"
)

func getOffer() (*webrtc.SessionDescription, error) {
	fmt.Print("Send the host code: ")

	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("read offer code: %w", err)
		}
		return nil, fmt.Errorf("offer code was not provided")
	}

	offerBase64 := strings.TrimSpace(scanner.Text())

	offerCompressed, err := base64.RawStdEncoding.DecodeString(offerBase64)
	if err != nil {
		return nil, fmt.Errorf("decode offer base64: %w", err)
	}

	gz, err := gzip.NewReader(bytes.NewReader(offerCompressed))
	if err != nil {
		return nil, fmt.Errorf("create gzip reader: %w", err)
	}
	defer gz.Close()

	sdpBytes, err := io.ReadAll(gz)
	if err != nil {
		return nil, fmt.Errorf("decompress offer SDP: %w", err)
	}

	offer := webrtc.SessionDescription{
		Type: webrtc.SDPTypeOffer,
		SDP:  string(sdpBytes),
	}

	return &offer, nil
}

func sendAnswer(answer *webrtc.SessionDescription) error {
	if answer == nil {
		return fmt.Errorf("answer is nil")
	}

	var buf bytes.Buffer

	gz := gzip.NewWriter(&buf)

	if _, err := gz.Write([]byte(answer.SDP)); err != nil {
		return fmt.Errorf("compress answer SDP: %w", err)
	}

	if err := gz.Close(); err != nil {
		return fmt.Errorf("close gzip writer: %w", err)
	}

	answerCompressed := buf.Bytes()

	answerBase64 := base64.RawStdEncoding.EncodeToString(answerCompressed)

	fmt.Println("Your connection code:")
	fmt.Println(answerBase64)

	return nil
}

// nolint:gocognit, cyclop
func main() {
	settingEngine := webrtc.SettingEngine{}

	settingEngine.SetICETimeouts(
		30*time.Second, // disconnectedTimeout
		5*time.Minute,  // failedTimeout
		2*time.Second,  // keepAliveInterval
	)

	api := webrtc.NewAPI(
		webrtc.WithSettingEngine(settingEngine),
	)

	config := webrtc.Configuration{
		ICEServers: []webrtc.ICEServer{
			{
				URLs: []string{
					"stun:stun.l.google.com:19302",
				},
			},
		},
	}

	peerConnection, err := api.NewPeerConnection(config)
	if err != nil {
		panic(err)
	}
	defer func() {
		if closeErr := peerConnection.Close(); closeErr != nil {
			fmt.Printf("cannot close peerConnection: %v\n", closeErr)
		}
	}()

	// Register data channel creation handling
	peerConnection.OnDataChannel(func(dataChannel *webrtc.DataChannel) {
		fmt.Printf("New DataChannel %s %d\n", dataChannel.Label(), dataChannel.ID())
		setupDataChannel(dataChannel)
	})

	peerConnection.OnICEGatheringStateChange(func(state webrtc.ICEGatheringState) {
		fmt.Println("ICE gathering state:", state.String())
	})

	peerConnection.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			fmt.Println("ICE gathering complete")
			return
		}

		fmt.Println("ICE candidate:", c.ToJSON().Candidate)
	})

	peerConnection.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed {
			// Wait until PeerConnection has had no network activity for 30 seconds or another failure.
			// It may be reconnected using an ICE Restart.
			// Use webrtc.PeerConnectionStateDisconnected if you are interested in detecting faster timeout.
			// Note that the PeerConnection may come back from PeerConnectionStateDisconnected.
			fmt.Println("Peer Connection has gone to failed exiting")
		}

		if state == webrtc.PeerConnectionStateClosed {
			// PeerConnection was explicitly closed. This usually happens from a DTLS CloseNotify
			fmt.Println("Peer Connection has gone to closed exiting")
			os.Exit(0)
		}

		if state == webrtc.PeerConnectionStateConnecting {
			fmt.Println("Просходит подключение...")
		}
	})

	offer, err := getOffer()
	if err != nil {
		panic(err)
	}

	if setErr := peerConnection.SetRemoteDescription(*offer); setErr != nil {
		panic(setErr)
	}

	answer, err := peerConnection.CreateAnswer(nil)
	if err != nil {
		panic(err)
	}

	gatheringComplete := webrtc.GatheringCompletePromise(peerConnection)

	if setErr := peerConnection.SetLocalDescription(answer); setErr != nil {
		panic(setErr)
	}

	select {
	case <-gatheringComplete:
		fmt.Println("ICE gathering complete")
	case <-time.After(15 * time.Second):
		panic(fmt.Errorf("ICE gathering timeout"))
	}

	fullAnswer := peerConnection.LocalDescription()

	if sendErr := sendAnswer(fullAnswer); sendErr != nil {
		panic(sendErr)
	}

	// Block forever
	select {}
}

func setupDataChannel(dataChannel *webrtc.DataChannel) {
	dataChannel.OnOpen(func() {
		fmt.Printf("Data channel '%s' open\n", dataChannel.Label())

		go func() {
			reader := bufio.NewReader(os.Stdin)
			for {
				fmt.Print("> ")
				line, err := reader.ReadString('\n')
				if err != nil {
					return
				}

				line = strings.TrimRight(line, "\r\n")
				if line == "" {
					continue
				}

				if err := dataChannel.SendText(line); err != nil {
					fmt.Println("send error:", err)
					return
				}
			}
		}()
	})

	dataChannel.OnMessage(func(msg webrtc.DataChannelMessage) {
		fmt.Printf("Message from DataChannel '%s': '%s'\n", dataChannel.Label(), string(msg.Data))
	})
}
