package enc28j60

import (
	"time"
)

// the ENC28J60 has 4 banks (0 through 3). It can only read/write to
// one at a time, and much switch between them by writing to ECON1 register.
func (d *Dev) setBank(address uint8) {
	bank := address & BANK_MASK
	if bank != d.Bank {
		d.writeOp(BIT_FIELD_CLR, ECON1, ECON1_BSEL1|ECON1_BSEL0)
		d.writeOp(BIT_FIELD_SET, ECON1, bank>>5)
		d.Bank = bank
	}
}

// readOp reads from a register defined in registers.go. It requires
// the ENC28J60 Bank be set beforehand.
//
// For ETH registers the response is: [don't-care, DATA].
// For MAC/MII registers (SPRD_MASK set) the response is: [don't-care, DUMMY, DATA]
// per datasheet §4.2.1.
func (d *Dev) readOp(op, address uint8) uint8 {
	d.enableCS()
	d.buf[0] = op | (address & ADDR_MASK)
	d.buf[1] = 0
	if address&SPRD_MASK != 0 {
		d.buf[2] = 0
		d.bus.Tx(d.buf[0:3], d.buf[3:6])
		d.disableCS()
		return d.buf[5]
	}
	d.bus.Tx(d.buf[0:2], d.buf[3:5])
	d.disableCS()
	return d.buf[4]
}

// writeOp writes to a register defined in registers.go. It requires
// the ENC28J60 Bank be set beforehand.
func (d *Dev) writeOp(op, address, data uint8) error {
	d.enableCS()
	d.buf[0] = op | (address & ADDR_MASK)
	d.buf[1] = data
	err := d.bus.Tx(d.buf[0:2], nil)
	d.disableCS()
	return err
}

func (d *Dev) read(address uint8) uint8 {
	d.setBank(address)
	return d.readOp(READ_CTL_REG, address)
}

func (d *Dev) write(address, data uint8) {
	d.setBank(address)
	d.writeOp(WRITE_CTL_REG, address, data)
}

// write16 writes to two contiguous 8 bit addresses (LSB first).
func (d *Dev) write16(addressL uint8, data uint16) {
	d.setBank(addressL)
	d.writeOp(WRITE_CTL_REG, addressL, uint8(data))
	d.writeOp(WRITE_CTL_REG, addressL+1, uint8(data>>8))
}

// writeRXReadPtr advances ERXRDPT to just before the given RX-buffer
// address, applying the ENC28J60 errata #14 workaround: ERXRDPT must
// only ever hold an odd value, otherwise the receive hardware can
// corrupt the circular buffer. RXSTOP_INIT is chosen odd so the
// wrap-to-RXSTOP case also satisfies the invariant.
func (d *Dev) writeRXReadPtr(next uint16) {
	var v uint16
	if next == RXSTART_INIT {
		v = RXSTOP_INIT
	} else {
		v = next - 1
	}
	d.write16(ERXRDPTL, v)
}

// write16 reads two contiguous 8 bit addresses and returns
// 16bit value LSB first.
func (d *Dev) read16(addressL uint8) uint16 {
	d.setBank(addressL)
	return uint16(d.readOp(READ_CTL_REG, addressL)) + uint16(d.readOp(READ_CTL_REG, addressL+1))<<8
}

// maxPHYPolls bounds the MISTAT.BUSY polling loop. A PHY register
// access takes ~10.24us per datasheet; at 15us between polls, 200
// iterations gives ~3ms of headroom before giving up.
const maxPHYPolls = 200

func (d *Dev) phyWrite(address uint8, data uint16) error {
	// set the PHY register address. this begins the transaction
	d.write(MIREGADR, address)
	// write the PHY data
	d.write16(MIWRL, data)
	// wait until the PHY write completes
	for i := 0; i < maxPHYPolls; i++ {
		if d.read(MISTAT)&MISTAT_BUSY == 0 {
			return nil
		}
		time.Sleep(time.Microsecond * 15)
	}
	return ErrIO
}

func (d *Dev) phyRead(address uint8) (uint16, error) {
	// set the PHY register address
	d.write(MIREGADR, address)
	d.writeOp(BIT_FIELD_SET, MICMD, MICMD_MIIRD)
	// Poll the MISTAT.BUSY bit to be certain that the operation is complete.
	var done bool
	for i := 0; i < maxPHYPolls; i++ {
		if d.read(MISTAT)&MISTAT_BUSY == 0 {
			done = true
			break
		}
		time.Sleep(time.Microsecond * 15)
	}
	// set bank 2 again
	d.setBank(MICMD)
	d.writeOp(BIT_FIELD_CLR, MICMD, MICMD_MIIRD)
	if !done {
		return 0, ErrIO
	}
	return d.read16(MIRDL), nil
}

// enableCS enables SPI communication on bus. Disables Interrupts.
// do not call enableCS twice before calling disable
func (d *Dev) enableCS() {
	d.CSB(false)
}

// disableCS ends SPI communication on bus
// always call disableCS after calling enable once
// critical part done
func (d *Dev) disableCS() {
	d.CSB(true)
}

// SDB enables serial print debugging of enc28j60 library
var SDB bool
