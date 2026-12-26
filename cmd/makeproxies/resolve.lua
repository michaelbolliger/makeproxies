-- SPDX-License-Identifier: GPL-3.0-or-later
-- Run by Resolve Studio's fuscript. Never use the editor's existing timeline.
local dir = os.getenv("MP_WORK")
local name = os.getenv("MP_PROJECT")
local pm, project, id
local function owned()
    local current = pm:GetCurrentProject()
    return id and current and current:GetUniqueId() == id and current:GetName() == name
end

local function cancelled()
    local f = io.open(dir .. "/cancel", "r")
    if f then f:close(); return true end
    return false
end

local function render()
    local resolve = assert(bmd.scriptapp("Resolve"), "Start Resolve Studio and enable Local external scripting")
    pm = resolve:GetProjectManager()
    assert(pm:GetCurrentProjectLibrary().ProjectLibraryType == "Local", "Select a local Resolve library")
    local current = pm:GetCurrentProject()
    if current then
        local root = current:GetMediaPool():GetRootFolder()
        -- Resolve lists contain a string-keyed metadata field even when empty.
        assert(current:GetName() == "Untitled Project" and current:GetTimelineCount() == 0
            and #root:GetClipList() == 0 and #root:GetSubFolderList() == 0
            and #current:GetRenderJobList() == 0 and not current:IsRenderingInProgress(),
            "Close your Resolve project and leave the empty Untitled Project open")
    end
    assert(not cancelled(), "Cancelled")
    project = assert(pm:CreateProject(name), "Cannot create temporary Resolve project")
    id = project:GetUniqueId()
    assert(owned(), "Cannot verify temporary project")
    local w, h = tonumber(os.getenv("MP_WIDTH")), tonumber(os.getenv("MP_HEIGHT"))
    local fps = os.getenv("MP_FPS")
    assert(project:SetSettings({timelineFrameRate=fps, timelineResolutionWidth=tostring(w),
        timelineResolutionHeight=tostring(h), timelineInputResMismatchBehavior="scaleToFit"}),
        "Resolve rejected the frame rate or resolution")
    local pool = project:GetMediaPool()
    local clips = assert(pool:ImportMedia({os.getenv("MP_SOURCE")}), "MXF import failed")
    assert(#clips == 1, "Expected a single X-OCN clip")
    local timeline = assert(pool:CreateTimelineFromClips("Makeproxies", {{mediaPoolItem=clips[1]}}),
        "Cannot create X-OCN timeline")
    assert(#timeline:GetItemListInTrack("video", 1) == 1, "Resolve cannot decode this X-OCN video")
    assert(project:SetCurrentRenderMode(1), "Single clip rendering unavailable")
    assert(project:SetCurrentRenderFormatAndCodec("mov", "ProRes422LT"), "ProRes 422 LT export unavailable")
    assert(project:SetRenderSettings({TargetDir=dir, CustomName="video", SelectAllFrames=true,
        ExportVideo=true, ExportAudio=false, FormatWidth=w, FormatHeight=h, FrameRate=tonumber(fps)}),
        "Resolve rejected render settings")
    local job = assert(project:AddRenderJob(), "Cannot queue X-OCN render")
    assert(owned() and not cancelled(), "Project changed or cancelled")
    assert(project:StartRendering({job}, false), "Cannot start X-OCN render")
    while project:IsRenderingInProgress() do
        assert(owned(), "Resolve project changed")
        if cancelled() then project:StopRendering(); break end
        local status = project:GetRenderJobStatus(job)
        print("MP_PROGRESS " .. tostring(status.CompletionPercentage or 0))
        io.flush()
        bmd.wait(0.25)
    end
    local status = project:GetRenderJobStatus(job)
    assert(status.JobStatus == "Complete", "Render " .. tostring(status.JobStatus) .. " " .. (status.Error or ""))
end

local ok, err = pcall(render)
if id and owned() and not project:IsRenderingInProgress() then
    if not (pm:CloseProject(project) and pm:DeleteProject(name)) then
        print("MP_WARNING Check temporary project " .. name)
    end
end
if ok then print("MP_COMPLETE") else print("MP_ERROR " .. tostring(err)) end
