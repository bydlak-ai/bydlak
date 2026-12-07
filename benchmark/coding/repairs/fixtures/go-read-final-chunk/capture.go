package fixture

import "io"

func Capture(r io.Reader) ([]byte, error) {
	buf := make([]byte, 256)
	var data []byte
	for {
		n, err := r.Read(buf)
		if err == io.EOF {
			return data, nil
		}
		if err != nil {
			return data, err
		}
		data = append(data, buf[:n]...)
	}
}
