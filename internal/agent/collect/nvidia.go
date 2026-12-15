package collect

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/TaakoOfficial/waywatch/internal/agentproto"
)

// NVIDIA GPUs are read from the XML report of `nvidia-smi -q -x`, the same
// interface netdata's collector uses. Element names (nvsmi_device DTD):
// utilization/gpu_util, encoder_util, decoder_util; fb_memory_usage/used,
// total; temperature/gpu_temp. Values look like "45 %", "1024 MiB", "50 C",
// or "N/A" when the GPU does not support the field.

type nvidiaLog struct {
	GPUs []nvidiaGPU `xml:"gpu"`
}

type nvidiaGPU struct {
	ID          string `xml:"id,attr"`
	ProductName string `xml:"product_name"`
	MinorNumber string `xml:"minor_number"`
	Utilization struct {
		GPU     string `xml:"gpu_util"`
		Encoder string `xml:"encoder_util"`
		Decoder string `xml:"decoder_util"`
	} `xml:"utilization"`
	FBMemory struct {
		Total string `xml:"total"`
		Used  string `xml:"used"`
	} `xml:"fb_memory_usage"`
	Temperature struct {
		GPU string `xml:"gpu_temp"`
	} `xml:"temperature"`
}

// nvValue parses "45 %", "1024 MiB" or "50 C". ok is false for N/A,
// "Not Supported", "[N/A]" and anything else that is not a number.
func nvValue(s string) (float64, string, bool) {
	s = strings.TrimSpace(s)
	num, unit, _ := strings.Cut(s, " ")
	v, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0, "", false
	}
	return v, strings.TrimSpace(unit), true
}

func nvBytes(s string) (float64, bool) {
	v, unit, ok := nvValue(s)
	if !ok {
		return 0, false
	}
	switch unit {
	case "B":
		return v, true
	case "KiB":
		return v * (1 << 10), true
	case "MiB":
		return v * (1 << 20), true
	case "GiB":
		return v * (1 << 30), true
	}
	return 0, false
}

// parseNvidiaXML converts the XML report into values.
func parseNvidiaXML(b []byte, out *values) (int, error) {
	var log nvidiaLog
	dec := xml.NewDecoder(strings.NewReader(string(b)))
	dec.Strict = false // the report references an external DTD
	if err := dec.Decode(&log); err != nil {
		return 0, err
	}
	for i, g := range log.GPUs {
		label := fmt.Sprintf("%d %s", i, strings.TrimSpace(g.ProductName))
		if v, _, ok := nvValue(g.Utilization.GPU); ok {
			out.add(agentproto.GPUUtilPercent, label, v)
		}
		if v, _, ok := nvValue(g.Utilization.Encoder); ok {
			out.add(agentproto.GPUEncPercent, label, v)
		}
		if v, _, ok := nvValue(g.Utilization.Decoder); ok {
			out.add(agentproto.GPUDecPercent, label, v)
		}
		used, okU := nvBytes(g.FBMemory.Used)
		total, okT := nvBytes(g.FBMemory.Total)
		if okU {
			out.add(agentproto.GPUMemUsedBytes, label, used)
		}
		if okT {
			out.add(agentproto.GPUMemTotalBytes, label, total)
		}
		if v, unit, ok := nvValue(g.Temperature.GPU); ok && unit == "C" {
			out.add(agentproto.GPUTempCelsius, label, v)
		}
	}
	return len(log.GPUs), nil
}

// nvidia runs nvidia-smi when present.
type nvidia struct {
	path    string
	missing string // reason when unavailable
}

func newNvidia(opt string) *nvidia {
	if opt == "off" {
		return &nvidia{missing: "disabled by configuration"}
	}
	path := opt
	if path == "" {
		p, err := exec.LookPath("nvidia-smi")
		if err != nil {
			return &nvidia{missing: "nvidia-smi not found on PATH (no NVIDIA driver, or not mounted into the container)"}
		}
		path = p
	}
	return &nvidia{path: path}
}

func (n *nvidia) collect(ctx context.Context, out *values, c *caps) {
	if n.path == "" {
		c.set(agentproto.CapNVIDIA, false, "", n.missing)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, n.path, "-q", "-x").Output()
	if err != nil {
		var ee *exec.ExitError
		reason := "nvidia-smi failed: " + err.Error()
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			reason = "nvidia-smi failed: " + strings.TrimSpace(string(ee.Stderr))
		}
		if len(reason) > 250 {
			reason = reason[:250]
		}
		c.set(agentproto.CapNVIDIA, false, "nvidia-smi -q -x", reason)
		return
	}
	count, err := parseNvidiaXML(b, out)
	if err != nil {
		c.set(agentproto.CapNVIDIA, false, "nvidia-smi -q -x", "could not parse nvidia-smi output: "+err.Error())
		return
	}
	if count == 0 {
		c.set(agentproto.CapNVIDIA, false, "nvidia-smi -q -x", "nvidia-smi reported no GPUs")
		return
	}
	c.set(agentproto.CapNVIDIA, true, "nvidia-smi -q -x", "encoder/decoder values are absent on GPUs that report N/A (e.g. MIG mode)")
}
