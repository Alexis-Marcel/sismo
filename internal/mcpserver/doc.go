// Package mcpserver serves sismo over MCP: tools to ask what is happening in
// the world (world_events, world_event, world_compare, world_search,
// world_status) and two resources, world://today and world://rising, the
// latter subscribable so a client hears when a story starts to rise. Outputs
// are compact JSON written for a language model: no embeddings, capped lists.
package mcpserver
