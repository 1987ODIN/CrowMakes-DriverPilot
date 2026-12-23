package main

import (
	"fmt"
	"strings"
)

type DIMM struct {
	Slot, Maker, Part string
	Capacity          uint64
	Kind, Configured  int
}

func (d DIMM) label() string {
	k := map[int]string{24: "DDR3", 26: "DDR4", 34: "DDR5", 30: "LPDDR4", 35: "LPDDR5"}[d.Kind]
	if k == "" {
		k = "Tipo desconhecido"
	}
	if d.Configured > 0 && d.Configured < 65535 {
		k += fmt.Sprintf("-%d", d.Configured)
	}
	return k
}
func capacity(n uint64) string {
	if n == 0 {
		return "Desconhecida"
	}
	return fmt.Sprintf("%g GB", float64(n)/(1<<30))
}
func (v Inventory) ram() string {
	if len(v.Memory) == 0 {
		return "RAM não comunicada pelo Windows"
	}
	var total uint64
	label := v.Memory[0].label()
	for _, m := range v.Memory {
		if m.Capacity == 0 {
			return "Capacidade incompleta"
		}
		total += m.Capacity
		if label != m.label() {
			label = "Ver módulos"
		}
	}
	return strings.TrimSpace(capacity(total) + " · " + label)
}
func (v Inventory) biosText() string {
	ver := display(v.BIOS)
	if s := localBIOS(v.BIOS); s != "" && v.supported() && s != v.BIOS {
		ver += "  (" + s + ")"
	}
	if v.BIOSDate != "" {
		ver += "  ·  " + v.BIOSDate
	}
	return ver
}
