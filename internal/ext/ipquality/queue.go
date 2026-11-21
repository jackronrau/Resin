package ipquality

import (
	"container/list"
	"net/netip"
)

type priority int

const (
	priorityOther priority = iota
	priorityHealthy
	priorityHigh
	priorityCount
)

type job struct {
	ip       netip.Addr
	priority priority
	queued   *list.Element
}

// workQueue is protected by the service mutex. An entry stays indexed from
// enqueue through completion, including the time a worker holds it.
type workQueue struct {
	levels   [priorityCount]list.List
	jobs     map[netip.Addr]*job
	inFlight int
}

func (q *workQueue) enqueue(ip netip.Addr, level priority) {
	if item := q.jobs[ip]; item != nil {
		if level > item.priority {
			if item.queued != nil {
				q.levels[item.priority].Remove(item.queued)
				item.queued = q.levels[level].PushBack(item)
			}
			item.priority = level
		}
		return
	}
	item := &job{ip: ip, priority: level}
	item.queued = q.levels[level].PushBack(item)
	q.jobs[ip] = item
}

func (q *workQueue) take() *job {
	for level := priorityHigh; level >= priorityOther; level-- {
		if front := q.levels[level].Front(); front != nil {
			item := q.levels[level].Remove(front).(*job)
			item.queued = nil
			q.inFlight++
			return item
		}
	}
	return nil
}

func (q *workQueue) finish(item *job, retry bool) {
	q.inFlight--
	if retry {
		item.queued = q.levels[item.priority].PushFront(item)
		return
	}
	delete(q.jobs, item.ip)
}
