package aoa

import (
	"bytes"
	"encoding/binary"
)

const (
	descMagicV2    = 3
	stringsMagic   = 2
	hasFSDesc      = 1
	hasHSDesc      = 2
	allCtrlRecip   = 64
	interfaceLabel = "Android Accessory Interface"
)

func interfaceDesc() []byte {
	return []byte{9, 4, 0, 0, 2, 0xff, 0xff, 0, 1}
}

func endpointDesc(addr byte, maxPacket uint16) []byte {
	b := []byte{7, 5, addr, 2, 0, 0, 0}
	binary.LittleEndian.PutUint16(b[4:], maxPacket)
	return b
}

func speedDescs(maxPacket uint16) []byte {
	var b []byte
	b = append(b, interfaceDesc()...)
	b = append(b, endpointDesc(0x81, maxPacket)...)
	b = append(b, endpointDesc(0x02, maxPacket)...)
	return b
}

func Descriptors() []byte {
	fs := speedDescs(64)
	hs := speedDescs(512)
	var body bytes.Buffer
	binary.Write(&body, binary.LittleEndian, uint32(hasFSDesc|hasHSDesc|allCtrlRecip))
	binary.Write(&body, binary.LittleEndian, uint32(3))
	binary.Write(&body, binary.LittleEndian, uint32(3))
	body.Write(fs)
	body.Write(hs)
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, uint32(descMagicV2))
	binary.Write(&out, binary.LittleEndian, uint32(8+body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

func Strings() []byte {
	var body bytes.Buffer
	binary.Write(&body, binary.LittleEndian, uint32(1))
	binary.Write(&body, binary.LittleEndian, uint32(1))
	binary.Write(&body, binary.LittleEndian, uint16(0x0409))
	body.WriteString(interfaceLabel)
	body.WriteByte(0)
	var out bytes.Buffer
	binary.Write(&out, binary.LittleEndian, uint32(stringsMagic))
	binary.Write(&out, binary.LittleEndian, uint32(8+body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}
