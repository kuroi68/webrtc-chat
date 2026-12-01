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

func sendOffer(offer *webrtc.SessionDescription) error {
	if offer == nil {
		return fmt.Errorf("offer is nil")
	}

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, err := gz.Write([]byte(offer.SDP))
	if err != nil {
		return err
	}

	if err := gz.Close(); err != nil {
		return err
	}

	offerCompressed := buf.Bytes()

	offerBase64 := base64.RawStdEncoding.EncodeToString(offerCompressed)
	fmt.Println("Your connection code:")
	fmt.Println(offerBase64)

	return nil
}

func getAnswer() (*webrtc.SessionDescription, error) {
	fmt.Print("Send the opponent's code: ")

	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("read answer code: %w", err)
		}
		return nil, fmt.Errorf("answer code was not provided")
	}

	answerBase64 := strings.TrimSpace(scanner.Text())
	answerCompressed, err := base64.RawStdEncoding.DecodeString(answerBase64)
	if err != nil {
		return nil, fmt.Errorf("decode answer base64: %w", err)
	}

	gz, err := gzip.NewReader(bytes.NewReader(answerCompressed))
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	sdpBytes, err := io.ReadAll(gz)
	if err != nil {
		return nil, err
	}

	sdp := string(sdpBytes)
	answer := webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  sdp,
	}

	return &answer, nil
}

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
			fmt.Printf("cannot close PeerConnection: %v\n", closeErr)
		}
	}()

	// Регистрируем обработчики до начала SDP/ICE negotiation,
	// чтобы не пропустить ранние события состояния.
	peerConnection.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		fmt.Printf("Peer Connection State has changed: %s\n", state.String())

		switch state {
		case webrtc.PeerConnectionStateConnecting:
			fmt.Println("Происходит подключение...")
		case webrtc.PeerConnectionStateConnected:
			fmt.Println("Peer connected")
		case webrtc.PeerConnectionStateFailed:
			fmt.Println("Peer Connection failed")
		case webrtc.PeerConnectionStateClosed:
			fmt.Println("Peer Connection closed")
		}
	})

	peerConnection.OnICEGatheringStateChange(func(state webrtc.ICEGatheringState) {
		fmt.Printf("ICE gathering state: %s\n", state.String())
	})

	peerConnection.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			fmt.Println("ICE gathering complete")
			return
		}

		fmt.Println("ICE candidate:", c.ToJSON().Candidate)
	})

	// Offer-side создаёт DataChannel сам.
	dataChannel, err := peerConnection.CreateDataChannel("game", nil)
	if err != nil {
		panic(err)
	}

	// Обработчики DataChannel нужно установить сразу, до соединения.
	setupDataChannel(dataChannel)

	// Non-trickle ICE: promise создаём ДО SetLocalDescription.
	gatheringComplete := webrtc.GatheringCompletePromise(peerConnection)

	offer, err := peerConnection.CreateOffer(nil)
	if err != nil {
		panic(err)
	}

	if err := peerConnection.SetLocalDescription(offer); err != nil {
		panic(err)
	}

	select {
	case <-gatheringComplete:
		fmt.Println("ICE gathering complete")
	case <-time.After(30 * time.Second):
		panic(fmt.Errorf(
			"ICE gathering timeout, current state: %s",
			peerConnection.ICEGatheringState().String(),
		))
	}

	// После завершения gathering берём именно LocalDescription,
	// потому что в нём уже находятся собранные ICE candidates.
	fullOffer := peerConnection.LocalDescription()
	if fullOffer == nil {
		panic("local SDP offer is nil")
	}

	if err := sendOffer(fullOffer); err != nil {
		panic(err)
	}

	answer, err := getAnswer()
	if err != nil {
		panic(err)
	}

	// Полученный от второго peer Answer становится RemoteDescription.
	if err := peerConnection.SetRemoteDescription(*answer); err != nil {
		panic(err)
	}

	// Держим процесс живым, пока работает P2P-соединение.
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
					fmt.Println("read error:", err)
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
		fmt.Printf(
			"Message from DataChannel '%s': '%s'\n",
			dataChannel.Label(),
			string(msg.Data),
		)
	})
}
