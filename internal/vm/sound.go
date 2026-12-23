package vm

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"

	"github.com/coder/websocket"
	"yesnas/internal/httpx"
)

// soundCard is at the address Intel chipsets use for it. A fixed address keeps the other hardware where it was, so Windows does not see new network cards.
var soundCard = []string{"-device", "ich9-intel-hda,id=hda,bus=pcie.0,addr=0x1b", "-device", "hda-output,bus=hda.0,audiodev=snd"}

const (
	soundRate = 48000 // the web page plays 16-bit stereo at this rate
	soundMax  = 1 << 20
)

// sound sends what the VM plays to the web page. It is a separate VNC connection, so sound and picture do not hold each other up.
func (s *Service) sound(w http.ResponseWriter, r *http.Request) {
	v, _, err := s.find(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	vnc, err := net.Dial("unix", s.run(v.ID, "vnc"))
	if err != nil {
		httpx.Fail(w, http.StatusConflict, errOff.Error())
		return
	}
	defer vnc.Close()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ctx := ws.CloseRead(r.Context())
	stop := context.AfterFunc(ctx, func() { _ = vnc.Close() })
	defer stop()
	_ = readSound(vnc, func(b []byte) error { return ws.Write(ctx, websocket.MessageBinary, b) })
}

// readSound asks QEMU for its sound and passes on each piece until the connection ends.
func readSound(c io.ReadWriter, play func([]byte) error) error {
	bad := errors.New("unexpected VNC message")
	if err := greet(c); err != nil {
		return err
	}
	if _, err := c.Write([]byte{2, 0, 0, 1, 0xff, 0xff, 0xfe, 0xfd}); err != nil { // only sound: encoding -259
		return err
	}
	b := make([]byte, 16)
	if _, err := io.ReadFull(c, b); err != nil {
		return err
	}
	if b[0] != 0 || int32(binary.BigEndian.Uint32(b[12:])) != -259 {
		return bad
	}
	ask := binary.BigEndian.AppendUint32([]byte{255, 1, 0, 2, 3, 2}, soundRate) // format: signed 16-bit, stereo
	if _, err := c.Write(append(ask, 255, 1, 0, 0)); err != nil {               // then start
		return err
	}
	for {
		if _, err := io.ReadFull(c, b[:4]); err != nil {
			return err
		}
		if b[0] != 255 || b[1] != 1 {
			return bad
		}
		if binary.BigEndian.Uint16(b[2:]) != 2 { // the VM started or stopped playing
			continue
		}
		if _, err := io.ReadFull(c, b[:4]); err != nil {
			return err
		}
		n := binary.BigEndian.Uint32(b)
		if n > soundMax {
			return bad
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(c, data); err != nil {
			return err
		}
		if err := play(data); err != nil {
			return err
		}
	}
}
