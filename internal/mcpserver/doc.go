// Package mcpserver serves sismo over MCP. Its tools ask what is happening in
// the world: world_events (the top stories), world_event (one story and its
// articles), world_compare (how each country tells it), world_search,
// world_stories and world_story (the storylines over weeks), world_live (live
// TV channels to watch a story) and world_status (the sources, the backlog);
// world_watch, its only write, adds and removes the watches of the radar.
// Its resources are world://today, world://rising and world://watch/{name},
// the last two subscribable, so a client hears when a story starts to rise or
// to match a watch. Outputs are compact JSON written for a language model: no
// embeddings, capped lists, one headline unless asked for detail.
package mcpserver
