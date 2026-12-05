# What the load balancer in front of Node A should do (2026-12-05)

Standing: undecided | kind: wanted | settled-by: the owner's choice among the options below

The owner asked for the load balancing to be configured correctly once
computers run from Node A. This is what exists, what a load balancer can and
cannot do for this system as built, and the options.

## What exists

- **The Mike site's name** resolves, through the proxy vendor, to a
  hosting-provider load balancer. The balancer passes port 443 untouched to
  Node A with the proxy-protocol header; Caddy on Node A ends TLS. Node B is
  listed as a second backend and switched off. Port 80 points at a port
  nothing listens on. There is no health check on 443 and no failover.
- **The Choir staging name** resolves straight to Node B, with no proxy
  vendor and no balancer in front.
- **Computers on Node A** are not reached through any of this. A browser
  always enters home's edge on Node B, and home forwards the request to the
  computer on Node A over the private tunnel, signed.

## What a balancer cannot do here today

It cannot spread or fail over Choir traffic between the nodes: only Node B
runs the edge, sign-in, the tape and the database. It cannot fail over Mike
either: Mike runs only on Node A. So today a balancer is one pipe to one
backend whichever way it is set.

## Options

1. **Remove it.** Point the Mike name (still proxied) straight at Node A and
   cancel the balancer. One hop and one bill fewer; nothing is lost because
   nothing is balanced. Caddy stops needing the proxy-protocol header from
   it. Undo: recreate a balancer and repoint the record.
2. **Make it the one front door for both nodes.** Put the Choir staging name
   behind it too, route by server name (Mike to Node A, Choir to Node B),
   add a TCP health check per backend, fix port 80 to redirect. Nothing is
   more available than today, but moving a service between nodes becomes a
   backend change on the balancer, immediate and reversible, with no DNS
   wait. Cost: Caddy on Node B must accept the proxy-protocol header from it
   or every client appears as the balancer; the staging name gains a hop.
3. **Real failover.** A second backend that can actually serve: the edge on
   both nodes, or home able to run on Node A. Not built; the balancer is the
   small part of that work.

## Recommendation

Option 1 now, and option 2 only as the first step of moving home to Node A,
if the owner wants that move: the front door is worth having at the moment
there is something to switch. Until the owner rules, nothing on the balancer
is changed; the site works through it as it is.

## Related

- [The Mike site's certificate expired behind the proxy](../problems/the-mike-site-certificate-expired-behind-the-proxy-2026-12-05.md)
