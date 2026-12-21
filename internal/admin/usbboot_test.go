package admin

import (
	"encoding/json"
	"testing"
)

func TestSticks(t *testing.T) {
	in := `{"blockdevices":[
	{"name":"sda","type":"disk","tran":"sata","size":500,"model":"HDD","children":[{"name":"sda1","type":"part","parttype":"c12a7328-f81f-11d2-ba4b-00a0c93ec93b","partn":1}]},
	{"name":"sdb","type":"disk","tran":"usb","size":16,"model":"SanDisk ","children":[{"name":"sdb1","type":"part","parttype":"0x0","partn":1,"label":"YESNAS"},{"name":"sdb2","type":"part","parttype":"0xef","partn":2}]},
	{"name":"sdc","type":"disk","tran":"usb","size":8,"model":null,"children":[{"name":"sdc1","type":"part","parttype":"0x83","partn":1}]},
	{"name":"sdd","type":"disk","tran":"usb","size":32,"model":"Live","children":[{"name":"sdd1","type":"part","parttype":"0xef","partn":1,"mountpoints":["/run/live/medium"]}]}
	]}`
	var all struct{ Blockdevices []blk }
	if err := json.Unmarshal([]byte(in), &all); err != nil {
		t.Fatal(err)
	}
	got := sticks(all.Blockdevices)
	if len(got) != 1 || got[0].Disk != "sdb" || got[0].part != "2" || got[0].Name != "SanDisk" {
		t.Fatalf("got %+v", got)
	}
}
