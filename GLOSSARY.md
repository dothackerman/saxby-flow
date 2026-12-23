# Delivery Workflow

Turning work that is already planned and marked ready into a pull request that is ready for review, without a human starting each step by hand. Planning the work is outside this context.

## Language

### What goes in

**Spec**:
An issue with one or more sub-issues that describe how to build it. A spec can itself have a parent.
_Avoid_: PRD, epic, parent issue

**Ticket**:
An issue with no sub-issues. It describes one piece of work and can belong to a **Spec** or stand alone.
_Avoid_: Task, sub-issue, standalone ticket (as a separate term)

**Work item**:
The starting point of a **Run**, either a **Spec** with its sub-issues or an individual **Ticket**. A ticket can be a work item even when it belongs to a spec.
_Avoid_: Job, input, target

### What happens

**Workflow**:
The definition: an ordered list of phases that turns a work item into a pull request ready for review.
_Avoid_: Workflow definition, pipeline, phase list

**Run**:
One execution of a workflow for one work item.
_Avoid_: Workflow run, execution, pipeline

**Phase**:
One step of a workflow with a single purpose (implementation, review, pull request). One or more agents carry it out.
_Avoid_: Step, stage

**Agent**:
One coding agent session working inside a phase of a run.
_Avoid_: Worker, helper agent, phase session

**Lead agent**:
The agent a phase starts. It may do the whole phase alone or start sub-agents for parts of it.
_Avoid_: Orchestrator, main agent, phase session

**Sub-agent**:
An agent started by a **Lead agent** or one of its direct sub-agents. The lead is at depth 0. Sub-agents at depth 1 may delegate once more. Those at depth 2 cannot delegate.
_Avoid_: Worker, helper agent, child agent

**Sub-agent name**:
A name that identifies a **Sub-agent** within its **Phase**, even after a **Revive**. The agent that delegates the work can choose the name or let sxf assign one.
_Avoid_: Terminal address

**Parent**:
The **Agent** that directly delegated a task to a **Sub-agent**. A depth-1 sub-agent remains the parent of a depth-2 sub-agent even when the **Lead agent** contacts it directly.

**Role**:
A kind of work for which a **Phase** fixes the model and thinking effort.
_Avoid_: Agent type, template

**Shipped skill**:
A skill that comes with sxf. Every install puts it into the repository again and replaces what was there.
_Avoid_: Bundled skill, default skill, upstream skill

**Report**:
An **Agent**'s statement that its work is done or blocked, with a reason when blocked. A **Sub-agent** may include its findings in the report.

**Follow-up assignment**:
Further work a **Parent** gives an existing **Sub-agent**. A question or progress update leaves the current assignment unchanged.

**Phase verdict**:
The **Report** a **Lead agent** makes about how its **Phase** ended. A **Phase** with no phase verdict is not done.
_Avoid_: Closing message, status, sentinel

**Harness**:
The coding agent program an **Agent** runs in, such as Claude Code, Codex or Pi.
_Avoid_: CLI, provider, agent program

**Provider**:
The source through which a **Harness** accesses a model. For example, Pi can use GitHub Copilot to access models from several model makers.

**Transcript**:
The record a **Harness** keeps of one **Agent**, from which the harness can bring that agent back.
_Avoid_: Session, conversation, rollout, history

**Agent access scope**:
The environment variable names and the writable folders outside the **Run worktree** that a **Run** gives to each of its **Agents**.
_Avoid_: Grant, permissions, sandbox config

**Known dev-tool**:
A development tool that sxf can find in a repository and whose folders sxf can find on a machine, so that it can propose them for the **Agent access scope**.
_Avoid_: Preset, tool profile, supported tool

### Stopping and coming back

**Stopped sub-agent**:
A **Sub-agent** whose current assignment was deliberately cancelled, along with any work it delegated. Its **Parent** can give it a new assignment, but a **Resume** leaves the cancelled work stopped.

**Removed sub-agent**:
A failed **Sub-agent** that no longer participates in the **Phase**. Its history remains available under its original **Sub-agent name**.

**Resume**:
Taking up a stopped **Run** where it stopped, whether or not the machine restarted in between.
_Avoid_: Restart, retry, recover

**Continue message**:
The message that tells an interrupted **Agent** to take up its work again.
_Avoid_: Resume message, nudge

**Lost**:
An **Agent** whose terminal ended because herdr or the machine stopped, not because the agent exited.
_Avoid_: Dead, crashed, gone

**Revive**:
To start a **Lost** **Agent** again from its **Transcript**, so that it can get its **Continue message**.
_Avoid_: Respawn, restore, resume (for one agent)

### Where it happens

**Run branch**:
The branch that collects all work of a run and becomes the pull request.
_Avoid_: Integration branch, feature branch

**Run worktree**:
The checkout of the run branch in which the phases of the run work.
_Avoid_: Workspace

**Base ref**:
The commit the run branch started from; review compares against it.
_Avoid_: Fixed point, base commit
