package oscollect

import "time"

func (c *Collector) IncludeProcesses(enabled bool) *Collector {
	c.includeProcesses = enabled
	return c
}

func (c *Collector) SetProcessLimit(limit int) *Collector {
	c.processLimit = limit
	return c
}

func (c *Collector) Snapshot() (*Snapshot, error) {
	return c.collect(nil, true)
}

func (c *Collector) CollectFromFiles(previous *Snapshot) (*Snapshot, error) {
	return c.collect(previous, previous == nil)
}

func (c *Collector) Sample(previous *Snapshot) (*Snapshot, error) {
	return c.collect(previous, false)
}

func (c *Collector) SampleAfter(previous *Snapshot, interval time.Duration) (*Snapshot, error) {
	if interval > 0 {
		time.Sleep(interval)
	}
	return c.Sample(previous)
}

func (c *Collector) collect(previous *Snapshot, warmup bool) (*Snapshot, error) {
	snapshot := &Snapshot{Timestamp: c.Now(), Warmup: warmup}
	c.collectSystem(snapshot)
	snapshot.Warmup = warmup
	c.readCPU(previous, snapshot)
	c.collectLoad(snapshot)
	c.collectMemory(previous, snapshot)
	c.collectPressure(snapshot)
	c.collectDisks(previous, snapshot)
	c.collectFilesystems(snapshot)
	c.collectNetwork(previous, snapshot)
	if c.includeProcesses {
		limit := c.processLimit
		if limit == 0 {
			limit = 10
		}
		c.collectProcesses(snapshot, limit)
	}
	c.collectCgroup(snapshot)
	return snapshot, nil
}
