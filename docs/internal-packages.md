# Internal package contracts

Module: `sixtopia.net/mmdvm-dmr`, Go 1.23, no cgo anywhere (cross-compiles with
`GOOS=linux GOARCH=arm GOARM=7`). Only the vocoder helper (C) touches the md380 code.

A **burst** is always 33 bytes (264 bits) exactly as on air and as carried in the
Homebrew `DMRD` payload: 108 bits payload | 48 bits sync or EMB+embedded | 108 bits payload.

## package dmr (`internal/dmr`) — layer 2 coding

```go
const BurstLen = 33

type DataType uint8
const (
    DTPIHeader DataType = 0; DTVoiceLCHeader = 1; DTTerminatorLC = 2; DTCSBK = 3
    DTMBCHeader = 4; DTMBCCont = 5; DTDataHeader = 6; DTRate12 = 7; DTRate34 = 8
    DTIdle = 9; DTRate1 = 10
    DTVoiceSync DataType = 0xF0 // voice burst A (carries sync)
    DTVoice     DataType = 0xF1 // voice bursts B-F (carry EMB)
)

type Sync int
const ( SyncNone Sync = iota; SyncBSVoice; SyncBSData; SyncMSVoice; SyncMSData;
        SyncTDMA1Voice; SyncTDMA1Data; SyncTDMA2Voice; SyncTDMA2Data )
func DetectSync(b []byte) Sync           // tolerant: <= 4 bit errors
func SetSync(b []byte, s Sync)

// Slot type (Golay 20,8,7): colour code + data type, only in data/control bursts.
func DecodeSlotType(b []byte) (cc uint8, dt DataType, ok bool)
func EncodeSlotType(b []byte, cc uint8, dt DataType)

// BPTC(196,96)
func BPTCDecode(b []byte) (payload [12]byte, ok bool)   // corrects single errors
func BPTCEncode(payload [12]byte, b []byte)              // fills the 196 info bits, leaves sync/slot type

// Link control (72 bits / 9 bytes)
type FLCO uint8
const ( FLCOGroup FLCO = 0; FLCOPrivate = 3; FLCOTalkerAliasHeader = 4; FLCOTalkerAlias1 = 5;
        FLCOTalkerAlias2 = 6; FLCOTalkerAlias3 = 7; FLCOGPSInfo = 8 )
type LC struct {
    PF bool; FLCO FLCO; FID uint8; Options uint8 // service options; bit7 = emergency, bit6 = privacy
    Dst, Src uint32
}
func (lc LC) Emergency() bool
func (lc LC) Bytes() [9]byte
func ParseLC(b [9]byte) LC
func DecodeFullLC(burst []byte, dt DataType) (LC, bool)  // voice LC header / terminator: BPTC + RS(12,9) with masks 0x96/0x99
func EncodeFullLC(lc LC, dt DataType, burst []byte)      // also usable for the 9-byte payload of other FLCOs (raw)
func DecodeFullLCRaw(burst []byte, dt DataType) ([9]byte, bool)

// EMB (QR 16,7,6) in voice bursts B-F
type EMB struct { CC uint8; PI bool; LCSS uint8 } // LCSS: 0 single, 1 first, 2 last, 3 continuation
func DecodeEMB(b []byte) (EMB, bool)
func EncodeEMB(e EMB, b []byte)

// Embedded signalling (32 bits) in bursts B-E
func GetEmbedded(b []byte) [4]byte
func SetEmbedded(b []byte, frag [4]byte)
// EmbeddedLC: 72-bit LC <-> 4 fragments (Hamming 16,11,4 + 5-bit checksum, 128-bit matrix).
func EncodeEmbeddedLC(lc [9]byte) [4][4]byte
type EmbeddedDecoder struct{ /* ... */ }
func (d *EmbeddedDecoder) Add(lcss uint8, frag [4]byte) (lc [9]byte, complete bool) // complete after LCSS=last with valid checksum
func (d *EmbeddedDecoder) Reset()

// Talker alias + embedded GPS
type TalkerAlias struct{ /* accumulates header+blocks */ }
func (t *TalkerAlias) Add(lc [9]byte) (alias string, complete bool)
func ParseGPSInfoLC(lc [9]byte) (lat, lon float64, ok bool)   // ETSI FLCO 8

// Voice payload: three 72-bit AMBE frames per burst (with FEC, as fed to the vocoder)
func ExtractAMBE(b []byte) [3][9]byte
func InsertAMBE(b []byte, f [3][9]byte)
func AMBEErrors(f [9]byte) int // corrected bit errors via Golay(24,12) + Golay(23,12) on A and B words; used for BER
var SilenceAMBE [9]byte          // a valid silence frame

// CSBK (BPTC, CRC mask 0xA5A5)
type CSBK struct { LB, PF bool; Opcode uint8; FID uint8; Data [8]byte } // Data = bytes 2..9
func DecodeCSBK(b []byte) (CSBK, bool)
func EncodeCSBK(c CSBK, b []byte)
func (c CSBK) Dst() uint32; func (c CSBK) Src() uint32   // bytes 4..6 / 7..9 for the common layout

// Data header (BPTC, CRC mask 0xCCCC), all DPF variants used on air
type DataHeader struct {
    Group bool; ResponseRequested bool; HeaderCompression bool
    DPF uint8; SAP uint8; PadOctets uint8; Dst, Src uint32
    BlocksToFollow uint8; FullMessage bool; ReSync bool; SendSeq uint8; FSN uint8 // confirmed/unconfirmed
    Class, Type, Status uint8                                                     // DPF response
    Raw [12]byte
}
func DecodeDataHeader(b []byte) (DataHeader, bool)
func EncodeDataHeader(h DataHeader, b []byte)   // computes CRC, fills slot type is caller's job

// Data block payloads after FEC
func DecodeRate12(b []byte) ([12]byte, bool) // = BPTCDecode
func EncodeRate12(p [12]byte, b []byte)
func DecodeRate34(b []byte) ([18]byte, bool) // trellis 3/4
func EncodeRate34(p [18]byte, b []byte)
func DecodeRate1(b []byte) ([24]byte, bool)
func EncodeRate1(p [24]byte, b []byte)

// CRCs
func CRC16CCITT(data []byte) uint16          // as used by DMR headers (caller applies mask)
func CRC9(data []byte, serial uint8) uint16  // confirmed data blocks (ETSI TS 102 361-1 B.3.10)
func CRC32Data(data []byte) uint32           // packet data CRC-32 (B.3.9), byte order per spec
func RS129Encode(data [9]byte) [3]byte

// Voice transmission builder: produces a full, valid transmission
type VoiceTx struct{ /* ... */ }
func NewVoiceTx(lc LC, cc uint8, ms bool) *VoiceTx   // ms=true -> MS sourced sync (hotspot RF TX uses BS sync)
func (v *VoiceTx) Header() [][]byte                  // N voice LC header bursts (default 3)
func (v *VoiceTx) Next(ambe [3][9]byte) []byte       // next voice burst A..F, rotates; embeds LC in B-E, null in F
func (v *VoiceTx) Terminator() []byte
func (v *VoiceTx) Seq() uint8                        // 0..5 of last returned burst
```

## package dmrdata (`internal/dmrdata`) — layer 3 data

Works on FEC-decoded block payloads; never touches bursts.

```go
// Reassembly
type Block struct{ Rate uint8 /* 12,34,1 */; Confirmed bool; Payload []byte /* 12/18/24 */ }
type Packet struct{ Header dmr.DataHeader-like fields copied: Src, Dst uint32; Group bool; SAP uint8;
                    Confirmed bool; Data []byte /* user data, pad + CRC32 removed */; CRCOK bool; FailedBlocks []int }
func Reassemble(h HeaderInfo, blocks []Block) (Packet, error)
// HeaderInfo.Prefix / Packet.Prefix: the 8 data octets of a proprietary data header (DPF 15,
// e.g. Motorola MFID 0x10) that preceded the blocks; Reassemble puts them in front of Data.
// The CRC32 is accepted computed with or without them.
func Segment(data []byte, rate uint8, confirmed bool) (padOctets uint8, blocks [][]byte) // adds pad + CRC32 (+ serial/CRC9)
func BuildResponseACK(h HeaderInfo) HeaderInfo // "all blocks received" response header fields

// IP
type UDP struct{ SrcIP, DstIP [4]byte; SrcPort, DstPort uint16; Payload []byte }
func ParseIPv4UDP(b []byte) (UDP, error)
func BuildIPv4UDP(u UDP) []byte
func ParseCompressedUDP(b []byte, src, dst uint32) (UDP, error) // ETSI UDP/IP header compression (SAP 3)
func RadioIP(id uint32, net uint8) [4]byte  // 12.x.y.z
func IPToID(ip [4]byte) uint32

// Motorola
type ARS struct{ Kind string /* "register","deregister","query","ack" */; Event uint8; ID string; Raw []byte }
func ParseARS(b []byte) (ARS, error); func BuildARSAck(...) []byte
type TMS struct{ Kind string /* "text","ack" */; Seq uint8; AckRequested bool; Text string; Raw []byte }
func ParseTMS(b []byte) (TMS, error); func BuildTMSText(text string, seq uint8, ackReq bool) []byte; func BuildTMSAck(seq uint8) []byte
type LRRPReport struct{ RequestID []byte; Result int; Lat, Lon float64; HasPos bool; Alt *float64; SpeedKmh *float64;
                        Heading *float64; RadiusM *float64; Time *time.Time; Kind string /* immediate,triggered,trigger_ack,... */ }
func ParseLRRP(b []byte) (LRRPReport, error)
func BuildLRRPImmediate(reqID []byte) []byte
func BuildLRRPTriggeredPeriodic(reqID []byte, intervalSec int) []byte
func BuildLRRPStop(reqID []byte) []byte
// Hytera + ETSI short data: best effort parsers
```

Ports: LRRP 4001, ARS 4005, TMS 4007, battery (IMPRES) 4012, job tickets 4013. Radio IP = 12.x.y.z from the 24-bit DMR ID.
