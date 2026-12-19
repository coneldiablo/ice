package pqchat

import (
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"time"
)

// DefaultPenguinPairs is the Danger Islands count reported by Borowicz et al. (2018).
// https://doi.org/10.1038/s41598-018-22313-w
const DefaultPenguinPairs uint32 = 751527

const (
	exporterLabel      = "EXPORTER-rechat-penguin-wind-v3"
	penguinOath        = "Рыба сдана, лёд одобрил"
	censusBaseSize     = 4 + len(time.DateOnly)
	censusSize         = censusBaseSize + 2 + 2 + 8
	MaxWindSpeedTenths = 6000
)

type Wind struct {
	SampleUTC   time.Time
	SpeedTenths uint16
	Direction   uint16
}

type Census struct {
	Pairs  uint32
	DayUTC string
	Wind   Wind
}

func exchangeCensus(tunnel *tls.Conn, server bool, census Census) (Census, error) {
	if server {
		if census.Pairs == 0 {
			return Census{}, errors.New("penguin census must contain at least one pair")
		}
		census.DayUTC = time.Now().UTC().Format(time.DateOnly)
		_, err := tunnel.Write(census.bytes())
		return census, err
	}
	var record [censusSize]byte
	if _, err := io.ReadFull(tunnel, record[:]); err != nil {
		return Census{}, err
	}
	census.Pairs = binary.BigEndian.Uint32(record[:4])
	census.DayUTC = string(record[4:censusBaseSize])
	if census.Pairs == 0 {
		return Census{}, errors.New("empty penguin census")
	}
	if _, err := time.Parse(time.DateOnly, census.DayUTC); err != nil {
		return Census{}, errors.New("invalid date in penguin census")
	}

	wind := record[censusBaseSize:]
	speed := binary.BigEndian.Uint16(wind[:2])
	direction := binary.BigEndian.Uint16(wind[2:4])
	sample := int64(binary.BigEndian.Uint64(wind[4:]))
	switch {
	case sample > 0 && speed <= MaxWindSpeedTenths && direction < 360:
		census.Wind = Wind{SampleUTC: time.Unix(sample, 0).UTC(), SpeedTenths: speed, Direction: direction}
	case sample != 0 || speed != 0 || direction != 0:
		return Census{}, errors.New("invalid wind in penguin census")
	}
	return census, nil
}

func (c Census) bytes() []byte {
	record := binary.BigEndian.AppendUint32(make([]byte, 0, censusSize), c.Pairs)
	record = append(record, c.DayUTC...)
	var sample uint64
	if !c.Wind.SampleUTC.IsZero() {
		sample = uint64(c.Wind.SampleUTC.Unix())
	}
	record = binary.BigEndian.AppendUint16(record, c.Wind.SpeedTenths)
	record = binary.BigEndian.AppendUint16(record, c.Wind.Direction)
	return binary.BigEndian.AppendUint64(record, sample)
}

func penguinKeys(state tls.ConnectionState, census Census) ([]byte, error) {
	// Weather, census, date and oath are public context. TLS supplies the secret.
	context := append(census.bytes(), penguinOath...)
	return state.ExportKeyingMaterial(exporterLabel, context, 2*keySize)
}
