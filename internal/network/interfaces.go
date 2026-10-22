package network

import "net"

func osInterfaceAddresses(name string) ([]string, error) {
	i, e := net.InterfaceByName(name)
	if e != nil {
		return nil, e
	}
	addresses, e := i.Addrs()
	if e != nil {
		return nil, e
	}
	r := []string{}
	for _, a := range addresses {
		r = append(r, a.String())
	}
	return r, nil
}
