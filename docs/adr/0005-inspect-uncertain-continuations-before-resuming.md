# Inspect uncertain continuation messages before resuming the phase

Herdr can accept a continue message just before sxf stops. A retry could send the message twice. If sxf assumes it arrived, an interrupted sub-agent could stay idle.

Before sending, sxf marks the attempt in the sub-agent’s interruption label. Once herdr confirms submission, sxf records that confirmation before clearing the label. The next `--resume` can then clear a confirmed submission without sending another message.

If submission is uncertain, sxf names the terminal for the operator to inspect and continues the other sub-agents it can safely resume. It waits for recovery before messaging the lead agent, resuming phase supervision, or advancing to the next phase. A lead agent already at work can keep working. This keeps an unresolved sub-agent from being left behind when the phase ends.
