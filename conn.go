package enc28j60

import (
	"io"
	"time"
)

type Packet struct {
	ic     *Dev
	cursor uint16
	end    uint16
}

// maxRXPolls bounds NextPacket's wait for a frame to arrive. At 1ms
// between polls this gives ~1s of headroom before reporting a deadline.
const maxRXPolls = 1000

func (d *Dev) NextPacket() (io.Reader, error) {
	var err error
	got := false
	for i := 0; i < maxRXPolls; i++ {
		if d.read(EPKTCNT) != 0 {
			got = true
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !got {
		return nil, ErrRXDeadlineExceeded
	}
	p := &Packet{ic: d} // Weird bug when creating Packet before read loop. LLVM on AVR is buggy and ic will be nil afterwards.
	// Set the read pointer to the start of the next packet
	d.write16(ERDPTL, d.nextPacketPtr)
	p.cursor = d.nextPacketPtr // Packet reader

	d.readBuffer(d.buf[:])
	d.nextPacketPtr = uint16(d.buf[0]) + uint16(d.buf[1])<<8
	// read the packet length (see datasheet page 43)
	plen := uint16(d.buf[2]) + uint16(d.buf[3])<<8 - 4 //remove the CRC count (minus 4)
	p.end = p.cursor + plen
	// read the receive status (see datasheet page 43)
	rxstat := uint16(d.buf[4]) + uint16(d.buf[5])<<8
	// check CRC and symbol errors (see datasheet page 44, table 7-3):
	// The ERXFCON.CRCEN is set by default. Normally we should not
	// need to check this.
	if (rxstat & 0x80) == 0 {
		err = ErrCRC
	}
	return p, err
}

func (p *Packet) Discard() error {
	if p.cursor != p.end {
		p.cursor = p.end
		p.ic.writeRXReadPtr(p.ic.nextPacketPtr)
		p.ic.writeOp(BIT_FIELD_SET, ECON2, ECON2_PKTDEC)
	}
	return nil
}

func (p *Packet) Read(buff []byte) (n int, err error) {
	// total remaining packet length
	plen := p.end - p.cursor
	if plen == 0 {
		return 0, io.EOF
	}
	if len(buff) == 0 {
		return 0, nil
	}
	// Limit retreive length if Total packet length is greater than buffer length
	if plen > uint16(len(buff)) {
		plen = uint16(len(buff))
	}
	// copy the packet from the receive buffer
	p.ic.readBuffer(buff[:plen])
	p.cursor += plen
	if p.cursor == p.end {
		// Free the RX buffer slot and decrement the packet counter only
		// once the full packet has been consumed. Advancing ERXRDPT
		// mid-packet risks letting the hardware overwrite unread bytes.
		p.ic.writeRXReadPtr(p.ic.nextPacketPtr)
		p.ic.writeOp(BIT_FIELD_SET, ECON2, ECON2_PKTDEC)
		err = io.EOF
	}
	return int(plen), err
}

func (d *Dev) Write(buff []byte) (uint16, error) {
	plen := uint16(len(buff))
	if plen+d.tcursor > MAX_FRAMELEN {
		d.tcursor = 0
		return 0, ErrBufferSize
	}

	d.write16(EWRPTL, TXSTART_INIT+d.tcursor)
	if d.tcursor == 0 {
		// write per-packet control byte (0x00 means use macon3 settings)
		d.writeOp(WRITE_BUF_MEM, 0, 0x00)
		d.tcursor++ // WBM spurious increment
	}
	// copy the packet into the transmit buffer
	d.writeBuffer(buff)
	d.tcursor += plen
	return plen, nil
}

func (d *Dev) Flush() error {
	d.write16(ETXNDL, TXSTART_INIT+d.tcursor-1) // subtract WBM spurious increment
	// send the contents of the transmit buffer onto the network
	d.writeOp(BIT_FIELD_SET, ECON1, ECON1_TXRTS)
	// Reset the transmit logic problem. See Rev. B4 Silicon Errata point 12.
	if d.read(EIR)&EIR_TXERIF != 0 {
		d.writeOp(BIT_FIELD_CLR, ECON1, ECON1_TXRTS)
	}
	d.tcursor = 0
	return nil
}
