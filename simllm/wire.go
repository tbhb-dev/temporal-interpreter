package simllm

import (
	"encoding/json"
	"fmt"
	"strings"
)

func (e *events) responses(c Call, p Reply, chunks []string) {
	id := fmt.Sprintf("resp_%d", c.ID)
	out := []obj{}
	response := obj{"id": id, "object": "response", "model": c.Model, "created_at": 1700000000 + c.ID, "status": "in_progress", "output": out, "error": nil, "incomplete_details": nil}
	if c.Stream {
		e.send("response.created", obj{"response": response})
		e.send("response.in_progress", obj{"response": response})
	}
	text := strings.Join(chunks, "")
	if len(chunks) > 0 {
		itemID := fmt.Sprintf("msg_%d", c.ID)
		item := obj{"type": "message", "id": itemID, "role": "assistant", "status": "in_progress", "content": []obj{}}
		part := obj{"type": "output_text", "text": "", "annotations": []any{}}
		if c.Stream {
			e.send("response.output_item.added", obj{"output_index": 0, "item": item})
			e.send("response.content_part.added", obj{"item_id": itemID, "output_index": 0, "content_index": 0, "part": part})
			for _, s := range chunks {
				e.send("response.output_text.delta", obj{"item_id": itemID, "output_index": 0, "content_index": 0, "delta": s, "logprobs": []any{}})
			}
			if e.cut {
				return
			}
			e.send("response.output_text.done", obj{"item_id": itemID, "output_index": 0, "content_index": 0, "text": text})
		}
		part["text"] = text
		item["content"] = []obj{part}
		item["status"] = "completed"
		if c.Stream {
			e.send("response.content_part.done", obj{"item_id": itemID, "output_index": 0, "content_index": 0, "part": part})
			e.send("response.output_item.done", obj{"output_index": 0, "item": item})
		}
		out = append(out, item)
	}
	if t := p.Tool; t != nil {
		i := len(out)
		itemID := fmt.Sprintf("fc_%d", c.ID)
		item := obj{"type": "function_call", "name": t.Name, "id": itemID, "call_id": t.ID, "arguments": "", "status": "in_progress"}
		if t.Namespace != "" {
			item["namespace"] = t.Namespace
		}
		raw, _ := json.Marshal(t.Input)
		if c.Stream {
			e.send("response.output_item.added", obj{"output_index": i, "item": item})
			e.send("response.function_call_arguments.delta", obj{"item_id": itemID, "output_index": i, "delta": string(raw)})
			if e.cut {
				return
			}
			e.send("response.function_call_arguments.done", obj{"item_id": itemID, "output_index": i, "arguments": string(raw), "name": t.Name})
		}
		item["arguments"] = string(raw)
		item["status"] = "completed"
		if c.Stream {
			e.send("response.output_item.done", obj{"output_index": i, "item": item})
		}
		out = append(out, item)
	}
	response["output"] = out
	response["status"] = "completed"
	if p.Stop == "length" {
		response["status"] = "incomplete"
		response["incomplete_details"] = obj{"reason": "max_output_tokens"}
	}
	response["usage"] = obj{"input_tokens": 12, "input_tokens_details": obj{"cached_tokens": 0}, "output_tokens": 6, "output_tokens_details": obj{"reasoning_tokens": 0}, "total_tokens": 18}
	if c.Stream {
		e.send("response."+response["status"].(string), obj{"response": response})
	} else {
		e.json(response)
	}
}

func (e *events) messages(c Call, p Reply, chunks []string) {
	content := []obj{}
	msg := obj{"type": "message", "role": "assistant", "model": c.Model, "id": fmt.Sprintf("msg_%d", c.ID), "content": content, "stop_reason": nil, "stop_sequence": nil, "usage": obj{"input_tokens": 12, "output_tokens": 0, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0}}
	if c.Stream {
		e.send("message_start", obj{"message": msg})
	}
	reason := "end_turn"
	if len(chunks) > 0 {
		if c.Stream {
			e.send("content_block_start", obj{"index": 0, "content_block": obj{"type": "text", "text": ""}})
			for _, s := range chunks {
				e.send("content_block_delta", obj{"index": 0, "delta": obj{"type": "text_delta", "text": s}})
			}
			if e.cut {
				return
			}
			e.send("content_block_stop", obj{"index": 0})
		}
		content = append(content, obj{"type": "text", "text": strings.Join(chunks, "")})
	}
	if t := p.Tool; t != nil {
		i := len(content)
		reason = "tool_use"
		block := obj{"type": "tool_use", "id": t.ID, "name": t.Name, "input": obj{}}
		if c.Stream {
			e.send("content_block_start", obj{"index": i, "content_block": block})
			raw, _ := json.Marshal(t.Input)
			e.send("content_block_delta", obj{"index": i, "delta": obj{"type": "input_json_delta", "partial_json": string(raw)}})
			if e.cut {
				return
			}
			e.send("content_block_stop", obj{"index": i})
		}
		block["input"] = t.Input
		content = append(content, block)
	}
	if p.Stop == "length" {
		reason = "max_tokens"
	}
	if c.Stream {
		e.send("message_delta", obj{"delta": obj{"stop_reason": reason, "stop_sequence": nil}, "usage": obj{"output_tokens": 6}})
		e.send("message_stop", obj{})
	} else {
		msg["content"] = content
		msg["stop_reason"] = reason
		msg["usage"].(obj)["output_tokens"] = 6
		e.json(msg)
	}
}

func (e *events) gemini(c Call, p Reply, chunks []string, sse bool) {
	var parts []obj
	if len(chunks) > 0 {
		if !c.Stream {
			chunks = []string{strings.Join(chunks, "")}
		}
		for _, s := range chunks {
			parts = append(parts, obj{"text": s})
		}
	}
	if t := p.Tool; t != nil {
		parts = append(parts, obj{"functionCall": obj{"name": t.Name, "args": t.Input, "id": t.ID}})
	}
	if c.Stream && !sse {
		e.w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(e.w, "[")
	}
	for i, part := range parts {
		batch := []obj{part}
		if !c.Stream {
			batch = parts
		}
		candidate := obj{"index": 0, "content": obj{"role": "model", "parts": batch}}
		data := obj{"modelVersion": c.Model, "responseId": fmt.Sprintf("sim_%d", c.ID), "candidates": []obj{candidate}}
		if !e.cut && (!c.Stream || i == len(parts)-1) {
			reason := "STOP"
			if p.Stop == "length" {
				reason = "MAX_TOKENS"
			}
			candidate["finishReason"] = reason
			data["usageMetadata"] = obj{"promptTokenCount": 12, "candidatesTokenCount": 6, "totalTokenCount": 18}
		}
		if !c.Stream {
			e.json(data)
			return
		}
		if sse {
			e.send("", data)
		} else {
			if i > 0 {
				fmt.Fprint(e.w, ",")
			}
			_ = json.NewEncoder(e.w).Encode(data)
		}
	}
	if !sse && !e.cut {
		fmt.Fprint(e.w, "]")
	}
}
