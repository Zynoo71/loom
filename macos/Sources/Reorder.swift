import SwiftUI

private let glide = Animation.spring(response: 0.3, dampingFraction: 0.85)

/// Reordering lets the items of a stack be dragged into a new order. It is a drag of its own, not the system's: the
/// system's drew the item again under the pointer, and on release that image and the item showed both. The order is
/// the stack's only once a drag ends: till then each item is drawn off its place, so where the items are holds for
/// the whole drag. Only short stacks (providers, agents) are reorderable: each item's frame is watched, which costs
/// on every step of a scroll.
@MainActor @Observable final class Reordering<Item: Identifiable & Equatable> {
    /// The item stays lifted after the pointer lets go, until it has settled into its place.
    fileprivate var liftedID: Item.ID?
    fileprivate var isPointerDown = false
    fileprivate var liftedItemOffset: CGFloat = 0
    fileprivate var targetIndex = 0
    @ObservationIgnored fileprivate var windowFrameByID: [Item.ID: CGRect] = [:]

    var isLifting: Bool { liftedID != nil }
    func isLifted(_ item: Item) -> Bool { liftedID == item.id }

    fileprivate func drawnOffset(of item: Item, in items: [Item]) -> CGFloat {
        guard let liftedID, let liftedIndex = items.firstIndex(where: { $0.id == liftedID }) else { return 0 }
        if item.id == liftedID { return liftedItemOffset }
        guard let index = items.firstIndex(of: item) else { return 0 }
        let wasPassedGoingDown = liftedIndex < index && index <= targetIndex
        let wasPassedGoingUp = targetIndex <= index && index < liftedIndex
        if wasPassedGoingDown { return -roomTaken(byItemAt: liftedIndex, in: items) }
        if wasPassedGoingUp { return roomTaken(byItemAt: liftedIndex, in: items) }
        return 0
    }

    /// An item takes its height and the space after it; the last one, the space before it.
    private func roomTaken(byItemAt index: Int, in items: [Item]) -> CGFloat {
        guard let frame = windowFrameByID[items[index].id] else { return 0 }
        if index + 1 < items.count, let nextFrame = windowFrameByID[items[index + 1].id] { return nextFrame.minY - frame.minY }
        if index > 0, let previousFrame = windowFrameByID[items[index - 1].id] { return frame.maxY - previousFrame.maxY }
        return frame.height
    }

    private func settledTop(ofItemAt liftedIndex: Int, in items: [Item]) -> CGFloat {
        guard let liftedFrame = windowFrameByID[items[liftedIndex].id],
              let targetFrame = windowFrameByID[items[targetIndex].id] else { return 0 }
        if targetIndex > liftedIndex { return targetFrame.maxY - liftedFrame.height }
        if targetIndex < liftedIndex { return targetFrame.minY }
        return liftedFrame.minY
    }

    fileprivate func drag(_ item: Item, by verticalTranslation: CGFloat, in items: [Item]) {
        guard items.count > 1 else { return }
        if !isPointerDown {
            isPointerDown = true
            liftedID = item.id
            targetIndex = items.firstIndex(of: item) ?? 0
        }
        defer { liftedItemOffset = verticalTranslation }
        guard let restingFrame = windowFrameByID[item.id] else { return }
        let draggedMidY = restingFrame.midY + verticalTranslation
        let indexUnderItem = items.indices.first { index in
            guard let frame = windowFrameByID[items[index].id] else { return false }
            return draggedMidY >= frame.minY && draggedMidY < frame.maxY
        }
        if let indexUnderItem, indexUnderItem != targetIndex { withAnimation(glide) { targetIndex = indexUnderItem } }
    }

    /// The stack takes the new order at once, without animation, the item still drawn where it was let go; from
    /// there it settles.
    fileprivate func drop(_ items: Binding<[Item]>, done: ([Item]) -> Void) {
        isPointerDown = false
        guard let liftedID, let liftedIndex = items.wrappedValue.firstIndex(where: { $0.id == liftedID }) else { return }
        let droppedIndex = targetIndex
        if droppedIndex != liftedIndex, let restingFrame = windowFrameByID[liftedID] {
            var order = items.wrappedValue
            let offsetFromNewPlace = restingFrame.minY + liftedItemOffset - settledTop(ofItemAt: liftedIndex, in: order)
            order.move(fromOffsets: IndexSet(integer: liftedIndex), toOffset: droppedIndex > liftedIndex ? droppedIndex + 1 : droppedIndex)
            var unanimated = Transaction()
            unanimated.disablesAnimations = true
            withTransaction(unanimated) {
                items.wrappedValue = order
                targetIndex = droppedIndex
                liftedItemOffset = offsetFromNewPlace
            }
            done(order)
        }
        withAnimation(glide) { liftedItemOffset = 0 } completion: {
            if !self.isPointerDown { self.liftedID = nil }
        }
    }
}

/// Located tells the stack where its item is. Drawn off its place, it is where it was: a drag moves no item's place.
private struct Located<Item: Identifiable & Equatable>: ViewModifier {
    let id: Item.ID
    let state: Reordering<Item>

    func body(content: Content) -> some View {
        // The frame is watched always: switching it on and off made each item a view anew, and those of before faded
        // out over the new ones as the dragged one settled.
        content.onGeometryChange(for: CGRect.self, of: { $0.frame(in: .global) }) { frame in
            state.windowFrameByID[id] = frame
        }
    }
}

extension View {
    /// On release, done gets the new order, when it changed.
    func reorderable<Item: Identifiable & Equatable>(_ item: Item, of items: Binding<[Item]>, in state: Reordering<Item>,
                                                     done: @escaping ([Item]) -> Void) -> some View {
        let isLifted = state.isLifted(item)
        return self
            .background {
                RoundedRectangle(cornerRadius: 9).fill(Ink.card)
                    .shadow(color: .black.opacity(0.14), radius: 10, y: 4)
                    .opacity(isLifted ? 1 : 0)
            }
            .offset(y: state.drawnOffset(of: item, in: items.wrappedValue))
            .zIndex(isLifted ? 1 : 0)
            .modifier(Located(id: item.id, state: state))
            .gesture(DragGesture(minimumDistance: 4, coordinateSpace: .global)
                .onChanged { state.drag(item, by: $0.translation.height, in: items.wrappedValue) }
                .onEnded { _ in state.drop(items, done: done) })
    }
}
