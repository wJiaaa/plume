// external_overrides.go 实现面向外部执行引擎的自定义/覆写预设过滤与用户个性化提示词导出，
// 确保仅导出用户自建或覆写的预设、自定义指令与非默认语气，绝不把 Plume 内置默认系统预设重复灌给外部引擎。
package prompt

import "strings"

var externalToneDirectives = map[Tone]string{
	ToneProfessional: "Tone and Style: Maintain a neutral, professional, matter-of-fact engineering tone.",
	ToneConcise:      "Tone and Style: Be extremely concise, direct, and terse. Skip unnecessary conversational filler and focus purely on action and code.",
	ToneCandid:       "Tone and Style: Be candid, pragmatic, and clear. Directly point out code flaws and architectural risks without sugarcoating.",
	ToneHumorous:     "Tone and Style: Be witty and subtly humorous while solving complex engineering problems effectively.",
}

// ExternalUserPromptInput 汇聚面向外部执行引擎导出的用户自定义覆写项（不含 Plume 内置默认预设）。
type ExternalUserPromptInput struct {
	Persona            *Persona
	CustomInstructions string
	Tone               Tone
}

// CustomOrOverriddenForRequest 仅在当前会话生效的身份预设属于用户自建或用户覆写的内置预设时返回 (persona, true)；
// 未修改的 Plume 内置默认预设（general / coding）返回 (Persona{}, false)，同时与 ForRequest 保持一致的首句锁定语义。
func (s *PresetStore) CustomOrOverriddenForRequest(sessionID, parentID string, persist bool) (Persona, bool) {
	if s == nil {
		return Persona{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, custom := s.resolveForRequestLocked(sessionID, parentID, persist)
	if !custom {
		return Persona{}, false
	}
	return p, true
}

// ExternalUserPromptForRequest 按会话冻结语义仅导出用户自建或覆写的预设、自定义指令与非默认语气；
// 若用户未做任何自定义覆写且保持默认语气，返回空字符串。
func (s *PresetStore) ExternalUserPromptForRequest(sessionID, parentID string, persist bool, customInstructions string, tone Tone) string {
	var personaPtr *Persona
	if p, ok := s.CustomOrOverriddenForRequest(sessionID, parentID, persist); ok {
		personaPtr = &p
	}
	return BuildExternalUserPrompt(ExternalUserPromptInput{
		Persona:            personaPtr,
		CustomInstructions: customInstructions,
		Tone:               tone,
	})
}

// ToneDirectiveForExternal 返回面向外部执行引擎的非默认语气指令；默认 friendly 或空值返回空字符串。
func ToneDirectiveForExternal(tone Tone) string {
	norm := Tone(strings.ToLower(strings.TrimSpace(string(tone))))
	if norm == "" || norm == ToneFriendly {
		return ""
	}
	return externalToneDirectives[norm]
}

// BuildExternalUserPrompt 将用户自定义/覆写预设、全局自定义指令与非默认语气拼装为紧凑的外部引擎系统提示词增量。
func BuildExternalUserPrompt(in ExternalUserPromptInput) string {
	var parts []string
	if in.Persona != nil {
		id := strings.TrimSpace(in.Persona.Identity)
		g := strings.TrimSpace(in.Persona.Guidelines)
		if id != "" || g != "" {
			var block strings.Builder
			block.WriteString("<user_persona>\n")
			if id != "" {
				block.WriteString(id)
			}
			if g != "" {
				if id != "" {
					block.WriteString("\n\n")
				}
				block.WriteString("Guidelines:\n")
				block.WriteString(g)
			}
			block.WriteString("\n</user_persona>")
			parts = append(parts, block.String())
		}
	}
	if custom := strings.TrimSpace(in.CustomInstructions); custom != "" {
		parts = append(parts, "<global_user_instructions>\nUser's personal instructions:\n"+custom+"\n</global_user_instructions>")
	}
	if directive := ToneDirectiveForExternal(in.Tone); directive != "" {
		parts = append(parts, directive)
	}
	return strings.Join(parts, "\n\n")
}

func isCustomOrOverriddenPersona(presetID string, p Persona) bool {
	id := strings.TrimSpace(p.Identity)
	g := strings.TrimSpace(p.Guidelines)
	if id == "" && g == "" {
		return false
	}
	pid := strings.TrimSpace(presetID)
	if base, isBuiltin := BuiltinPersona(pid); isBuiltin {
		return id != strings.TrimSpace(base.Identity) || g != strings.TrimSpace(base.Guidelines)
	}
	if pid != "" && pid != "inherited" {
		return true
	}
	return !isUnmodifiedBuiltinPersona(p)
}

func isUnmodifiedBuiltinPersona(p Persona) bool {
	id := strings.TrimSpace(p.Identity)
	g := strings.TrimSpace(p.Guidelines)
	for _, bid := range BuiltinIDs {
		base, ok := BuiltinPersona(bid)
		if ok && id == strings.TrimSpace(base.Identity) && g == strings.TrimSpace(base.Guidelines) {
			return true
		}
	}
	return false
}
