# A signed instruction whose VM id is "/" reaches the state root (2026-12-06)

Standing: governing | kind: happened | settled-by: the repair landing on main, and the hostile-id test that carries "/", "//", "." and ".." passing on it

## Problem

A site controller turns a VM id from a home-signed instruction into a
directory under its state root. The check that the id is a single path
element compares the id with its own base name. For the id `/` the base
name is `/`, so the check passes and the directory is the state root
itself, which holds every VM's directory and the controller's state files.

## Evidence

- Found by review seat 1 on the service VM site fence (station S2a), then
  confirmed by the builder on main as it stands: with the id `/`, a signed
  `stop` answered 200 and a signed `status` answered 200 with the state
  root's contents.
- Only home signs instructions, and nothing in the code sends that id. A
  guest cannot reach this route.

## Belief

Not exploitable without home's signing key or a bug in home that builds an
instruction from an unchecked id. It is a missing bound on a host
controller's input all the same, and with service VMs the state root will
hold a second kind of directory.

## Remaining error

The repair (refuse any separator, `.`, `..` and the empty id in the one
function that builds the path) is in the S2a commit, which is under review
and has not landed. Whether any other path builder takes a VM id without
that function has not been searched.
